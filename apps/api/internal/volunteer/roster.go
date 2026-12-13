package volunteer

import "slices"

// Row is what the roster filters and counts read of an application.
type Row struct {
	Status, Mode string
	Answers      Answers
}

// Filter is the roster's filters; an empty one is not set.
type Filter struct {
	Status string
	// Mode is how they want to help (the mode column).
	Mode string
	// Role is an in-person role and Block an in-person time block.
	Role, Block string
	// Topic is one an online mentor can help with and OnlineBlock an online hour.
	Topic, OnlineBlock string
}

// Matches reports whether a row matches every filter that is set. A role or time
// block is an in-person answer, a topic or online hour an online one, so an
// online-only mentor matches neither of the first two.
func (f Filter) Matches(r Row) bool {
	a := r.Answers
	switch {
	case f.Status != "" && r.Status != f.Status,
		f.Mode != "" && r.Mode != f.Mode,
		f.Role != "" && (!InPerson(a.Mode) || !slices.Contains(a.Roles, f.Role)),
		f.Block != "" && (!InPerson(a.Mode) || !slices.Contains(a.Availability, f.Block)),
		f.Topic != "" && (!Online(a.Mode) || !slices.Contains(a.Topics, f.Topic)),
		f.OnlineBlock != "" && (!Online(a.Mode) || !slices.Contains(a.OnlineAvailability, f.OnlineBlock)):
		return false
	}
	return true
}

// Count is how many are approved and how many still wait.
type Count struct{ Approved, Pending int }

// Coverage is who could cover what: counts per in-person time block and role, and
// per online hour block and mentor topic, split by whether the person is already
// approved or still waiting, so organizers see both the roster they have and the
// one they could have. Someone who chose both counts in both halves. Declined and
// withdrawn people cover nothing. ByMode is how many chose each way of helping,
// by the same split, and ByStatus how many are in each status.
type Coverage struct {
	Blocks, Roles, OnlineBlocks, Topics, ByMode map[string]*Count
	ByStatus                                    map[string]int
}

func zeroed(ids []string) map[string]*Count {
	m := make(map[string]*Count, len(ids))
	for _, id := range ids {
		m[id] = &Count{}
	}
	return m
}

// CoverageOf counts every row, whatever filter the list is under.
func CoverageOf(rows []Row) Coverage {
	c := Coverage{
		Blocks: zeroed(Blocks), Roles: zeroed(Roles), OnlineBlocks: zeroed(OnlineBlocks),
		Topics: zeroed(Topics), ByMode: zeroed(Modes),
		ByStatus: map[string]int{},
	}
	for _, s := range Statuses {
		c.ByStatus[s] = 0
	}
	for _, r := range rows {
		c.ByStatus[r.Status]++
		if r.Status != "approved" && r.Status != "pending" {
			continue
		}
		bump := func(counts map[string]*Count, id string) {
			// An id the form no longer offers (an older application) is not counted.
			if n := counts[id]; n != nil {
				if r.Status == "approved" {
					n.Approved++
				} else {
					n.Pending++
				}
			}
		}
		bump(c.ByMode, r.Mode)
		if InPerson(r.Answers.Mode) {
			for _, id := range r.Answers.Availability {
				bump(c.Blocks, id)
			}
			for _, id := range r.Answers.Roles {
				bump(c.Roles, id)
			}
		}
		if Online(r.Answers.Mode) {
			for _, id := range r.Answers.OnlineAvailability {
				bump(c.OnlineBlocks, id)
			}
			for _, id := range r.Answers.Topics {
				bump(c.Topics, id)
			}
		}
	}
	return c
}
