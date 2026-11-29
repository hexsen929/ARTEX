package kb

import "testing"

func TestPOCLibraryFiltersApplyBeforeLimit(t *testing.T) {
	entries := []Entry{{Code: "verified", Title: "alpha", Category: "protocol", Polarity: "positive", Verified: true, Score: 100}, {Code: "context", Title: "alpha", Category: "protocol", Polarity: "context", Score: 10}, {Code: "negative", Title: "alpha", Category: "protocol", Polarity: "negative", Score: 1}}
	verified := false
	result := Rank(entries, Query{Q: "alpha", Verified: &verified, Limit: 1})
	if len(result.Ammo) != 0 || len(result.Playbook) != 1 {
		t.Fatal("verified=false was ignored", result)
	}
	result = Rank(entries, Query{Q: "alpha", Polarity: "negative", Limit: 1})
	if len(result.Negative) != 1 {
		t.Fatal("polarity filtered after limit", result)
	}
}

func TestPOCLibraryRejectsMalformedMetadata(t *testing.T) {
	for _, entry := range []Entry{{Title: "fixture", Category: "protocol", Kind: "poc|script"}, {Title: "fixture", Category: "protocol", Content: "contains\x00null"}} {
		if err := entry.Validate(); err == nil {
			t.Fatal("malformed entry accepted", entry)
		}
	}
}
