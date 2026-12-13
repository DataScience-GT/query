package schedule

import "time"

func ptr[T any](v T) *T { return &v }

func at(text string) time.Time {
	instant, err := time.Parse(time.RFC3339, text)
	if err != nil {
		panic(err)
	}
	return instant
}

func task(entryID, challengeID string) PlanTask {
	return PlanTask{EntryID: entryID, ChallengeID: challengeID, Sponsor: challengeID != "general"}
}

func room(id, challengeID, buildingID string) PlanRoom {
	return PlanRoom{ID: id, ChallengeID: challengeID, BuildingID: buildingID}
}
