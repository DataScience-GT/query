package hackathon

import (
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// The application form is held to the rules the zod schema had. What the schema
// can say (lengths, ranges, the choices) the request message says. This is what it
// cannot: the answers that are trimmed before they are measured, the links, and the
// graduation year, which is relative to now.

var httpScheme = regexp.MustCompile(`(?i)^https?://`)

// form collects what is wrong with an application, with the words zod used.
type form struct{ violations []rpc.Violation }

func (f *form) add(field, message string) {
	f.violations = append(f.violations, rpc.Violation{Field: field, Message: message})
}

func tooBig(n int) string { return fmt.Sprintf("Too big: expected string to have <=%d characters", n) }

// trimmed is z.string().trim().min(1, message).max(limit): the value as stored.
func (f *form) trimmed(field, value string, limit int, message string) string {
	v := jstext.Trim(value)
	switch {
	case v == "":
		f.add(field, message)
	case utf8.RuneCountInString(v) > limit:
		f.add(field, tooBig(limit))
	}
	return v
}

// optionalTrimmed is z.string().trim().max(limit).optional(), stored as NULL when
// it is absent or blank.
func (f *form) optionalTrimmed(field string, value *string, limit int) *string {
	if value == nil {
		return nil
	}
	v := jstext.Trim(*value)
	if utf8.RuneCountInString(v) > limit {
		f.add(field, tooBig(limit))
	}
	return blankToNil(v)
}

func blankToNil(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// link is a URL that is http or https, or empty, as stored: NULL when empty.
// zod ran the scheme check whether or not the URL parsed, and the union with the
// empty string reported only the URL's own issues.
func (f *form) link(field string, value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	if _, ok := jstext.URLProtocol(*value); !ok {
		f.add(field, "Invalid URL")
	}
	if !httpScheme.MatchString(*value) {
		f.add(field, "Must start with http:// or https://")
	}
	if utf8.RuneCountInString(*value) > 500 {
		f.add(field, tooBig(500))
	}
	return value
}

// application is the answers of a registration, the same whether they are
// inserted or replace a pending application. A nullable answer left out is NULL
// and a flag left out is false, which is what the columns defaulted to.
func application(in *queryv1.HackathonServiceRegisterRequest, year int) (dbq.UpdateMyRegistrationParams, error) {
	var f form
	a := dbq.UpdateMyRegistrationParams{
		FirstName: &in.FirstName, LastName: &in.LastName, Phone: &in.Phone, Age: &in.Age,
		Gender: in.Gender, Pronouns: in.Pronouns, Race: in.Race, Underrepresented: flag(in.Underrepresented),
		School: &in.School, Major: &in.Major, GraduationYear: &in.GraduationYear,
		LevelOfStudy: &in.LevelOfStudy, Country: &in.Country, FirstGeneration: flag(in.FirstGeneration),
		HackathonsAttended: in.HackathonsAttended,
		ShirtSize:          in.ShirtSize, DietaryRestrictions: append([]string{}, in.DietaryRestrictions...),
		EmergencyContact: in.EmergencyContact, EmergencyPhone: in.EmergencyPhone, NeedsHardware: flag(in.NeedsHardware),
		IsGtStudent: in.IsGtStudent, IsDsgtMember: in.IsDsgtMember, AttendedHacklyticsBefore: in.AttendedHacklyticsBefore,
		UsCitizen: &in.UsCitizen, TravelReimbursement: in.TravelReimbursement,
		TravelDistance: &in.TravelDistance, TravelMethod: &in.TravelMethod, ReferralSource: &in.ReferralSource,
		RamadanFasting: in.RamadanFasting, Excitement: &in.Excitement, MlhInformationalEmails: flag(in.MlhInformationalEmails),
	}
	if low, high := year-1, year+8; int(in.GraduationYear) < low {
		f.add("graduation_year", fmt.Sprintf("Too small: expected number to be >=%d", low))
	} else if int(in.GraduationYear) > high {
		f.add("graduation_year", fmt.Sprintf("Too big: expected number to be <=%d", high))
	}
	a.ResumeUrl = f.link("resume_url", in.ResumeUrl)
	a.LinkedinUrl = f.link("linkedin_url", in.LinkedinUrl)
	a.GithubUrl = f.link("github_url", in.GithubUrl)

	essay := func(field, value, message string) *string {
		v := f.trimmed(field, value, 2000, message)
		return &v
	}
	short := func(field, value, message string) *string {
		v := f.trimmed(field, value, 100, message)
		return &v
	}
	a.WhyAttend = essay("why_attend", in.WhyAttend, "Tell us what you hope to learn or gain")
	a.TechJourney = essay("tech_journey", in.TechJourney, "Tell us about your journey in tech")
	a.HelpfulFeedback = essay("helpful_feedback", in.HelpfulFeedback, "Tell us about the most helpful feedback you've gotten")
	a.DreamBuild = essay("dream_build", in.DreamBuild, "Tell us what you would build")
	a.TrackInterest = short("track_interest", in.TrackInterest, "Pick the track you are most interested in")
	a.TravelFromCity = short("travel_from_city", in.TravelFromCity, "City is required")
	a.TravelFromCountry = short("travel_from_country", in.TravelFromCountry, "Country is required")
	a.AnythingElse = f.optionalTrimmed("anything_else", in.AnythingElse, 2000)
	a.TravelFromState = f.optionalTrimmed("travel_from_state", in.TravelFromState, 100)
	a.FavoriteFlower = f.optionalTrimmed("favorite_flower", in.FavoriteFlower, 60)
	a.FavoriteSnack = f.optionalTrimmed("favorite_snack", in.FavoriteSnack, 60)

	if len(f.violations) > 0 {
		return a, rpc.Invalid(f.violations...)
	}
	return a, nil
}

func flag(v *bool) *bool {
	b := v != nil && *v
	return &b
}
