package volunteer

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// Answers is what a volunteer application holds. Which fields are asked depends
// on how the person wants to help (Mode): in person needs availability, shirt
// size and a phone; an online mentor needs topics, online hours and a line of
// experience, with no shirt size, diet or phone to give; both needs both sets.
type Answers struct {
	Mode         string `json:"mode"`
	Affiliation  string `json:"affiliation"`
	Acknowledged bool   `json:"acknowledged"`
	// Phone is for day-of contact: in person and both need one, and an online-only
	// mentor may give one.
	Phone string `json:"phone"`

	// In person and both.
	Availability []string `json:"availability"`
	Roles        []string `json:"roles"`
	// Experience is event or volunteering experience.
	Experience string `json:"experience"`
	ShirtSize  string `json:"shirtSize"`
	// Dietary are chips as the hacker form stores them; "Other: <text>" carries the free text.
	Dietary []string `json:"dietary"`

	// Online and both.
	Topics []string `json:"topics"`
	// TopicOther is the text behind the "other" topic.
	TopicOther         string   `json:"topicOther"`
	OnlineAvailability []string `json:"onlineAvailability"`
	// MentorExperience is a line on what they have done that qualifies them to mentor.
	MentorExperience string `json:"mentorExperience"`
}

// Violation is one thing wrong with an answer, with the message the person reads.
type Violation struct{ Field, Message string }

// jsSpace is a character that JavaScript's \s matches.
const jsSpace = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var phoneShape = regexp.MustCompile(`^[0-9+().` + jsSpace + `-]*$`)

const phoneShapeMessage = "Use digits, spaces and + ( ) - only."

// checker collects violations as zod did, and keeps the answers that passed.
type checker struct{ violations []Violation }

func (c *checker) add(field, message string) {
	c.violations = append(c.violations, Violation{field, message})
}

// codePoints is zod's length of a string: code points, not UTF-16 units.
func codePoints(s string) int { return utf8.RuneCountInString(s) }

// oneOf checks every picked id is offered, then returns them in the form's own
// order, once each, so counts and exports read the same.
func (c *checker) oneOf(field string, picked, offered []string, atLeastOne string) []string {
	invalid := false
	for _, id := range picked {
		if !slices.Contains(offered, id) {
			invalid = true
			c.add(field, fmt.Sprintf("Invalid option: expected one of %s", quoted(offered)))
		}
	}
	if atLeastOne != "" && len(picked) == 0 {
		c.add(field, atLeastOne)
	}
	if invalid {
		return nil
	}
	var ordered []string
	for _, id := range offered {
		if slices.Contains(picked, id) {
			ordered = append(ordered, id)
		}
	}
	return ordered
}

func quoted(ids []string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = `"` + id + `"`
	}
	return strings.Join(q, "|")
}

// optionalText is a trimmed string that may be left blank, kept to max code points.
func (c *checker) optionalText(field, s string, max int, tooLong string) string {
	s = jstext.Trim(s)
	if codePoints(s) > max {
		c.add(field, tooLong)
	}
	return s
}

func (c *checker) requiredPhone(s string) string {
	s = jstext.Trim(s)
	if codePoints(s) < 7 {
		c.add("phone", "Enter a phone number we can reach on event days.")
	}
	if codePoints(s) > 25 {
		c.add("phone", "That phone number is too long.")
	}
	if !phoneShape.MatchString(s) {
		c.add("phone", phoneShapeMessage)
	}
	return s
}

// An online mentor may leave the phone blank; if they give one it has to be one.
func (c *checker) optionalPhone(s string) string {
	s = jstext.Trim(s)
	if codePoints(s) > 25 {
		c.add("phone", "That phone number is too long.")
	}
	if s != "" && (codePoints(s) < 7 || !phoneShape.MatchString(s)) {
		c.add("phone", phoneShapeMessage)
	}
	return s
}

func (c *checker) inPerson(in Answers, out *Answers) {
	out.Availability = c.oneOf("availability", in.Availability, Blocks, "Pick at least one time block you can cover.")
	out.Roles = c.oneOf("roles", in.Roles, Roles, "")
	out.Experience = c.optionalText("experience", in.Experience, 1000, "Keep it under 1,000 characters.")
	if slices.Contains(ShirtSizes, in.ShirtSize) {
		out.ShirtSize = in.ShirtSize
	} else {
		c.add("shirtSize", "Choose a shirt size.")
	}
	before := len(c.violations)
	if len(in.Dietary) > 10 {
		c.add("dietary", "Too big: expected array to have <=10 items")
	}
	for _, d := range in.Dietary {
		d = jstext.Trim(d)
		switch {
		case codePoints(d) < 1:
			c.add("dietary", "Too small: expected string to have >=1 characters")
		case codePoints(d) > 100:
			c.add("dietary", "Too big: expected string to have <=100 characters")
		}
		out.Dietary = append(out.Dietary, d)
	}
	if len(c.violations) == before && slices.ContainsFunc(out.Dietary, func(d string) bool { return d == "Other" || d == "Other:" }) {
		c.add("dietary", "Tell us your dietary restriction.")
	}
}

func (c *checker) online(in Answers, out *Answers) {
	out.Topics = c.oneOf("topics", in.Topics, Topics, "Pick at least one topic you can help with.")
	out.TopicOther = c.optionalText("topicOther", in.TopicOther, 60, "Keep the topic under 60 characters.")
	out.OnlineAvailability = c.oneOf("onlineAvailability", in.OnlineAvailability, OnlineBlocks, "Pick at least one time you can be online.")
	out.MentorExperience = jstext.Trim(in.MentorExperience)
	switch {
	case out.MentorExperience == "":
		c.add("mentorExperience", "Add a line about your experience.")
	case codePoints(out.MentorExperience) > 500:
		c.add("mentorExperience", "Keep it under 500 characters.")
	}
}

// Validate holds in to what the form requires for its mode. It returns the
// answers as they are kept (trimmed, in the form's order, with every key the mode
// does not ask dropped) and the violations, in the order the form reads them.
// With any violation the answers are not to be used.
func Validate(in Answers) (Answers, []Violation) {
	if !slices.Contains(Modes, in.Mode) {
		return Answers{}, []Violation{{"mode", "Choose how you want to help."}}
	}
	var c checker
	out := Answers{Mode: in.Mode}
	if slices.Contains(Affiliations, in.Affiliation) {
		out.Affiliation = in.Affiliation
	} else {
		c.add("affiliation", "Choose what describes you.")
	}
	if InPerson(in.Mode) {
		c.inPerson(in, &out)
	}
	if Online(in.Mode) {
		c.online(in, &out)
	}
	if in.Mode == "online" {
		out.Phone = c.optionalPhone(in.Phone)
	} else {
		out.Phone = c.requiredPhone(in.Phone)
	}
	if in.Acknowledged {
		out.Acknowledged = true
	} else {
		c.add("acknowledged", "Confirm that you understand how volunteers are confirmed.")
	}
	if len(c.violations) == 0 && Online(in.Mode) && slices.Contains(out.Topics, "other") && out.TopicOther == "" {
		c.add("topicOther", "Tell us which other topic you can help with.")
	}
	return out, c.violations
}

// JSON is what is written to the answers column: the keys the mode asks and no
// others. The text behind "other" is kept only while "other" is picked, so a topic
// changed after typing it leaves nothing stale. An empty experience, topic text
// or optional phone is left out, as it was when zod turned "" into undefined.
func (a Answers) JSON() []byte {
	m := map[string]any{"mode": a.Mode, "affiliation": a.Affiliation, "acknowledged": a.Acknowledged}
	if InPerson(a.Mode) {
		m["availability"], m["roles"], m["shirtSize"], m["dietary"] = nonNil(a.Availability), nonNil(a.Roles), a.ShirtSize, nonNil(a.Dietary)
		if a.Experience != "" {
			m["experience"] = a.Experience
		}
	}
	if Online(a.Mode) {
		m["topics"], m["onlineAvailability"], m["mentorExperience"] = nonNil(a.Topics), nonNil(a.OnlineAvailability), a.MentorExperience
		if a.TopicOther != "" && slices.Contains(a.Topics, "other") {
			m["topicOther"] = a.TopicOther
		}
	}
	if a.Phone != "" {
		m["phone"] = a.Phone
	}
	out, _ := json.Marshal(m)
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ParseStored reads the answers column back.
func ParseStored(raw []byte) (Answers, error) {
	var a Answers
	err := json.Unmarshal(raw, &a)
	return a, err
}
