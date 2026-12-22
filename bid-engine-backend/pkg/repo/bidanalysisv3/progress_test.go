package bidanalysisv3

import "testing"

func TestStageAndFactSubtaskWeightsSumExactly(t *testing.T) {
	stageSum := int32(0)
	factWeight := int32(0)
	for _, s := range Stages {
		if s.Weight <= 0 {
			t.Fatalf("stage %s has non-positive weight %d", s.Name, s.Weight)
		}
		stageSum += s.Weight
		if s.Name == "chapter_fact_extracting" {
			factWeight = s.Weight
		}
	}
	if stageSum != 100 {
		t.Fatalf("stage weights sum = %d, want 100", stageSum)
	}
	subtaskSum := int32(0)
	for name, w := range factSubtaskWeights {
		if w <= 0 {
			t.Fatalf("fact subtask %s has non-positive weight %d", name, w)
		}
		subtaskSum += w
	}
	if subtaskSum != factWeight {
		t.Fatalf("fact subtask weights sum = %d, want chapter_fact_extracting weight %d", subtaskSum, factWeight)
	}
	for taskType, subtask := range factSubtaskTaskTypes {
		if _, ok := factSubtaskWeights[subtask]; !ok {
			t.Fatalf("task_type %s maps to unknown subtask %s", taskType, subtask)
		}
	}
}
