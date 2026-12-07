// ports: packages/api/src/services/judging/{calibration,placements,queue}.ts (golden vectors)
package grade_test

import (
	"encoding/json"
	"os"
)

// golden.json holds what the TypeScript calibrate, computePlacements, queueOrder and
// formatScore produced for these inputs, so the port must match them number for number.
var golden = func() (g struct {
	Calibrate map[string]struct {
		Adjusted map[string]float64
		Judges   []struct {
			JudgeID, ChallengeID  string
			Evaluations           int
			Offset, Spread, Drift float64
		}
	}
	Placements map[string][]struct {
		Scope, ScopeLabel, EntryID string
		Placement                  int
		Score, RawScore            float64
		EvaluationCount            int
	}
	QueueOrder     map[string][]string
	QueueEntries   []string
	QueueChallenge string
	FormatScore    []struct {
		Score float64
		Text  string
	}
}) {
	data, err := os.ReadFile("testdata/golden.json")
	if err == nil {
		err = json.Unmarshal(data, &g)
	}
	if err != nil {
		panic(err)
	}
	return g
}()
