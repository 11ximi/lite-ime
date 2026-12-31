package engine

import "testing"

func TestChoiceFeaturesUseOnlyPathEvidence(t *testing.T) {
	// Structural checks on the feature order are covered through the real model
	// in preference/pipeline tests; here we guard the schema length.
	if len(ChoiceFeatureNames) != len(ChoiceVector{}) {
		t.Fatalf("schema names %d, vector %d", len(ChoiceFeatureNames), len(ChoiceVector{}))
	}
	if ChoiceFeatureNames[4] != "start" || ChoiceFeatureNames[9] != "abbrev" {
		t.Fatal(ChoiceFeatureNames)
	}
}
