package grade

// HoldsEveryRating is HasEveryRating for the queries that count evaluations in the
// database instead of loading them. The same rule, so a count an organiser or a
// hacker reads is the number placings rank on: an evaluation counts once it holds a
// rating for every rating item of the rubric, whether or not a written response was
// left empty.
//
// It is a condition for a query that reads judging_evaluation under its own name, as
// every query that uses it does. hackathonParam is the placeholder the query binds the
// edition id to ("$1"), for the rubric the evaluation was written against. A query
// written for sqlc copies this text, as sqlc cannot splice one in.
func HoldsEveryRating(hackathonParam string) string {
	return `(
  select count(*) from judging_evaluation_rating as r
  where r.evaluation_id = judging_evaluation.id
) >= (
  select count(*) from judging_rubric_item as i
  where i.hackathon_id = ` + hackathonParam + ` and i.kind = 'rating'
)`
}
