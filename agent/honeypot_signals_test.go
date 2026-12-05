package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/honeydetect"
)

func TestServiceObservationPreservesBodyAndExplicitTLSProvenance(t *testing.T) {
	var item assetInputItem
	if err := json.Unmarshal([]byte(`{"type":"service","url":"https://fixture.invalid:8443/","http_body":"My Resource/","tls_cert_subject":"CN=Nepenthes Development Team","tls_certificate_source":"connection_peer"}`), &item); err != nil {
		t.Fatal(err)
	}
	v := item.honeypotObservation()
	if v.Port == nil || *v.Port != 8443 || v.Body == nil || *v.Body != "My Resource/" || v.OriginCertificate {
		t.Fatalf("observation fields lost: %+v", v)
	}
	if got := honeydetect.Evaluate(v); got.Score != 0.1 {
		t.Fatalf("peer TLS should be excluded while body remains available: %+v", got)
	}
	item.TLSCertificateSource = "origin_observed"
	if got := honeydetect.Evaluate(item.honeypotObservation()); got.Score != 0.5 {
		t.Fatalf("explicitly reported origin certificate was dropped: %+v", got)
	}
	tooLong := strings.Repeat("x", 65537)
	item.HTTPBody = &tooLong
	if validateHoneypotInput(item) == nil {
		t.Fatal("oversized body accepted")
	}
}

func TestInsertAssetsStoresPassiveSignalsWithoutExtraProbes(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	ts := NewToolSet(nil, "fixture")
	ts.SetAssetStore(d.Assets(), d.Companies())
	enr := &fakeEnrich{}
	ts.SetEnrich(enr)
	rawURL := fmt.Sprintf("https://body-signal-%d.invalid/", time.Now().UnixNano())
	defer d.Exec(`DELETE FROM assets WHERE url=$1`, rawURL)
	out := callInsertAssets(t, ts, map[string]any{"assets": []any{map[string]any{"type": "service", "url": rawURL, "http_body": "My Resource/ SYNTHETIC_PRIVATE_BODY"}}})
	if errs, _ := out["errors"].([]any); len(errs) != 0 {
		t.Fatal(errs)
	}
	results, _ := out["results"].([]any)
	if len(results) != 1 {
		t.Fatal(out)
	}
	id := int64(results[0].(map[string]any)["id"].(float64))
	items, err := d.Assets().HoneypotSignalsByAssetIDs(t.Context(), []int64{id})
	if err != nil || len(items) != 1 || items[0].Score != 0.1 {
		t.Fatal(items, err)
	}
	if len(enr.probed) != 1 {
		t.Fatal("static classification created an extra probe", enr.probed)
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), "SYNTHETIC_PRIVATE_BODY") {
		t.Fatal("body persisted in signal metadata")
	}
}
