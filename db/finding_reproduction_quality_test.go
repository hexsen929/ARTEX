package db

import "testing"

func TestShortestPathBoundAndActualDifference(t *testing.T) {
	valid := &Reproduction{
		EntryPoint: "fixture",
		Steps: []ReproductionStep{
			{Title: "observe", Request: "GET /fixture", Response: "synthetic"},
			{Title: "confirm", Request: "GET /fixture?id=1", Response: "synthetic"},
			{Title: "save", Request: "GET /fixture?id=2", Response: "synthetic"},
		},
		ShortestPath:          []ShortestPathStep{{Title: "confirm", Request: "GET /fixture?id=1", Expected: "fixture response"}},
		ActualChainDifference: "The setup request establishes the baseline before the confirming request.",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid shortest path rejected: %v", err)
	}
	withoutDifference := *valid
	withoutDifference.ActualChainDifference = "short"
	if err := withoutDifference.Validate(); err == nil {
		t.Fatal("longer actual chain without an explanation was accepted")
	}
	tooLong := *valid
	tooLong.ShortestPath = make([]ShortestPathStep, 6)
	if err := tooLong.Validate(); err == nil {
		t.Fatal("shortest path over five steps was accepted")
	}
	missingRequest := *valid
	missingRequest.ShortestPath = []ShortestPathStep{{Title: "confirm", Expected: "fixture response"}}
	if err := missingRequest.Validate(); err == nil {
		t.Fatal("shortest path without a request was accepted")
	}
}
