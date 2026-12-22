package seed

const fall2026 = "Fall 2026"

// clubProject is a row of the public roster. A project with a commitment also
// has an open initiative that members can apply to.
type clubProject struct {
	slug, name, status, lead, summary string
	tech                              []string
	repo, join, capacity, term        string
	sortOrder                         int
	commitment                        string
	maxMembers                        int // 0 for no cap
}

var roster = []clubProject{
	{
		slug: "roboinvesting", name: "Roboinvesting", status: "active", lead: "Andrew Hlavacek",
		summary:    "Systematic trading research: strategy backtests, technical indicators, and a dashboard over the results.",
		tech:       []string{"Python", "Pandas", "Backtesting", "Dashboards"},
		repo:       "https://github.com/DataScience-GT/RoboinvestingDashboard",
		capacity:   "Recruiting 4-6 members",
		term:       fall2026,
		sortOrder:  10,
		commitment: "A few hours a week", maxMembers: 6,
	},
	{
		slug: "arc", name: "ARC", status: "active", lead: "Murilo Gustineli",
		summary:   "The club's applied research group: Kaggle competitions and CLEF/TREC research tracks, run as a seminar.",
		tech:      []string{"Machine Learning", "PyTorch", "Competitions", "Research"},
		join:      "https://dsgt-arc.org/join",
		term:      fall2026,
		sortOrder: 20,
	},
	{
		slug: "dsgt-website", name: "DS@GT Website", status: "active", lead: "Aamogh Sawant",
		summary:    "The site you are on, plus the member portal behind it: membership, events, check-in, and bootcamp.",
		tech:       []string{"TypeScript", "Next.js", "Go", "Connect", "Postgres"},
		repo:       "https://github.com/DataScience-GT/query",
		capacity:   "Capped at 6 members",
		term:       fall2026,
		sortOrder:  30,
		commitment: "A few hours a week", maxMembers: 6,
	},
	{
		slug: "deep-learning-playground", name: "Deep Learning Playground", status: "revived",
		summary:    "Restarting this term. A web app where people new to deep learning can load a dataset and try PyTorch modules without writing code. Needs a lead.",
		tech:       []string{"PyTorch", "Django", "TypeScript", "Docker"},
		repo:       "https://github.com/DataScience-GT/Deep-Learning-Playground",
		term:       fall2026,
		sortOrder:  40,
		commitment: "Flexible while it restarts",
	},
	{
		slug: "sports-analytics", name: "Sports Analytics", status: "revived",
		summary:    "Restarting this term around the AthleticsScrapers collection work, with open-ended sports modelling once the data is flowing. Needs a lead.",
		tech:       []string{"Python", "Web Scraping", "Statistical Modeling"},
		repo:       "https://github.com/DataScience-GT/DSGT-AthleticsScrapers",
		term:       fall2026,
		sortOrder:  50,
		commitment: "Flexible while it restarts",
	},
	{
		slug: "atlcrime", name: "AtlCrime", status: "needs_lead",
		summary:    "A heatmap of safety across Atlanta built from public crime data. Listed so somebody can pick it up: there is no lead today.",
		tech:       []string{"Python", "Geospatial", "Data Visualization"},
		repo:       "https://github.com/DataScience-GT/AtlCrime",
		term:       fall2026,
		sortOrder:  60,
		commitment: "Flexible",
	},

	// Past: history only, no application.
	{
		slug: "deep-learning-playground-2021", name: "Deep Learning Playground (2021-2023)", status: "past", lead: "Noah Iversen",
		summary:   "The original build: visualising backpropagation and architecture tweaks in the browser, in real time.",
		tech:      []string{"AWS", "Docker", "PyTorch", "TypeScript", "Next.js", "Django"},
		repo:      "https://github.com/DataScience-GT/Deep-Learning-Playground",
		sortOrder: 110,
	},
	{
		slug: "ai-driven-investment-platform", name: "AI-Driven Investment Platform", status: "past", lead: "Aryan Hazra",
		summary:   "NLP that helped investors reach goals conversationally, adapting to client information rather than static robo-investing inputs.",
		tech:      []string{"NLP", "Machine Learning", "Python", "Data Analytics"},
		sortOrder: 120,
	},
	{
		slug: "furnichanter", name: "Furnichanter", status: "past", lead: "Jane Ivanova",
		summary:   "Computer vision for interior design: search furniture by image, generate custom 3D models from text.",
		tech:      []string{"Deep Learning", "3D Modeling", "Python", "Computer Vision"},
		sortOrder: 130,
	},
	{
		slug: "kaggle-clef", name: "Kaggle CLEF", status: "past", lead: "Anthony Miyaguchi",
		summary:   "A seminar-styled introduction to data science competitions, building ML systems for the CLEF 2025 tracks.",
		tech:      []string{"Python", "Machine Learning", "Data Science"},
		sortOrder: 140,
	},
	{
		slug: "sports-analysis-2024", name: "Sports Analysis (2024)", status: "past", lead: "Casper Guo",
		summary:   "Open-ended sports research: NFL performance projections, optimal NBA rosters, and betting-odds differences.",
		tech:      []string{"Python", "Machine Learning", "Statistical Modeling"},
		repo:      "https://github.com/DataScience-GT/FA24-Sports-Analysis",
		sortOrder: 150,
	},
}

// clubProjects writes the roster and the initiatives behind it, owned by the
// seeded admin until the real leads have accounts. The roster upserts on its
// slug, an initiative is matched on its title.
func (s seeder) clubProjects() {
	s.exec(`INSERT INTO project_leader (user_id) VALUES ($1) ON CONFLICT DO NOTHING`, adminID)
	for _, p := range roster {
		var initiative *string
		if p.commitment != "" {
			s.exec(`UPDATE initiative SET leader_user_id = $2, summary = $3, description = $3, commitment = $4, max_members = $5,
					status = 'open', updated_at = $6
				WHERE title = $1`, p.name, adminID, p.summary, p.commitment, nullable(p.maxMembers), s.now)
			s.exec(`INSERT INTO initiative (id, leader_user_id, title, summary, description, commitment, max_members, status, updated_at)
				SELECT $1::uuid, $2, $3, $4, $4, $5, $6::int, 'open', $7::timestamptz WHERE NOT EXISTS (SELECT 1 FROM initiative WHERE title = $3)`,
				id("initiative", p.slug), adminID, p.name, p.summary, p.commitment, nullable(p.maxMembers), s.now)
			initiative = &p.name
		}
		s.exec(`INSERT INTO club_project (slug, name, status, lead_name, summary, tech, repo_url, join_url, capacity_note, term, initiative_id, sort_order, is_published)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, (SELECT id FROM initiative WHERE title = $11 LIMIT 1), $12, true)
			ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, status = EXCLUDED.status, lead_name = EXCLUDED.lead_name,
				summary = EXCLUDED.summary, tech = EXCLUDED.tech, repo_url = EXCLUDED.repo_url, join_url = EXCLUDED.join_url,
				capacity_note = EXCLUDED.capacity_note, term = EXCLUDED.term, initiative_id = EXCLUDED.initiative_id,
				sort_order = EXCLUDED.sort_order, is_published = EXCLUDED.is_published, updated_at = $13`,
			p.slug, p.name, p.status, nullable(p.lead), p.summary, p.tech, nullable(p.repo), nullable(p.join), nullable(p.capacity),
			nullable(p.term), initiative, p.sortOrder, s.now)
	}
}
