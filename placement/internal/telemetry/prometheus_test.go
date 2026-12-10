package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPerNodeOptionalFreshnessFromAgeQuery(t *testing.T) {
	// Realistic Prometheus instant query responses: value[0] is ALWAYS the query evaluation
	// timestamp (now), even for stale samples. Real sample age comes from the second query
	// `time() - timestamp(<selector>)`.
	const (
		evalTime   = 1796834971.398
		valueQuery = `ue_request_upf_placement_window_attempts{job="ue-telemetry-placement",node=~"gnb1|gnb-2|gnb-3"} / 5`
		ageQuery   = `time() - timestamp(ue_request_upf_placement_window_attempts{job="ue-telemetry-placement",node=~"gnb1|gnb-2|gnb-3"})`
	)

	var valueResult, ageResult []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var res []map[string]any
		switch q {
		case valueQuery:
			res = valueResult
		case ageQuery:
			res = ageResult
		default:
			http.Error(w, "unexpected query: "+q, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "vector",
				"result":     res,
			},
		})
	}))
	defer srv.Close()

	prom := NewPrometheus(srv.URL, 30)
	prom.Now = func() float64 { return evalTime }

	t.Run("60s_old_sample_is_stale_despite_recent_eval_timestamp_and_core_ignored", func(t *testing.T) {
		valueResult = []map[string]any{
			{"metric": map[string]string{"node": "gnb1"}, "value": []any{evalTime, "80"}},
			{"metric": map[string]string{"node": "gnb-2"}, "value": []any{evalTime, "10"}},  // evalTime == now, but 60s old
			{"metric": map[string]string{"node": "gnb-3"}, "value": []any{evalTime, "10"}},  // missing from age query
			{"metric": map[string]string{"node": "core-5g"}, "value": []any{evalTime, "0"}}, // core ignored
		}
		ageResult = []map[string]any{
			{"metric": map[string]string{"node": "gnb1"}, "value": []any{evalTime, "0.252"}},
			{"metric": map[string]string{"node": "gnb-2"}, "value": []any{evalTime, "60.0"}},
			{"metric": map[string]string{"node": "core-5g"}, "value": []any{evalTime, "500.0"}},
		}
		vals, fresh, err := prom.PerNodeOptional(context.Background(), valueQuery, ageQuery, []string{"gnb1", "gnb-2", "gnb-3"}, 15)
		if err != nil {
			t.Fatalf("PerNodeOptional failed: %v", err)
		}
		if !fresh["gnb1"] || vals["gnb1"] != 80 {
			t.Fatalf("expected gnb1 fresh=80, got fresh=%v val=%v", fresh["gnb1"], vals["gnb1"])
		}
		if fresh["gnb-2"] {
			t.Fatalf("expected 60s-old gnb-2 to be stale despite recent evaluation timestamp")
		}
		if fresh["gnb-3"] {
			t.Fatalf("expected gnb-3 missing from age query to not be fresh")
		}
		if _, ok := fresh["core-5g"]; ok {
			t.Fatalf("unexpected core-5g in fresh map")
		}
	})

	t.Run("missing_from_value_query_is_not_fresh", func(t *testing.T) {
		valueResult = []map[string]any{
			{"metric": map[string]string{"node": "gnb1"}, "value": []any{evalTime, "10"}},
		}
		ageResult = []map[string]any{
			{"metric": map[string]string{"node": "gnb1"}, "value": []any{evalTime, "1.0"}},
			{"metric": map[string]string{"node": "gnb-2"}, "value": []any{evalTime, "1.0"}},
		}
		_, fresh, err := prom.PerNodeOptional(context.Background(), valueQuery, ageQuery, []string{"gnb1", "gnb-2"}, 15)
		if err != nil {
			t.Fatalf("PerNodeOptional failed: %v", err)
		}
		if !fresh["gnb1"] || fresh["gnb-2"] {
			t.Fatalf("expected only gnb1 fresh, got %v", fresh)
		}
	})

	t.Run("empty_vectors_before_traffic_return_empty_without_error", func(t *testing.T) {
		valueResult = []map[string]any{}
		ageResult = []map[string]any{}
		vals, fresh, err := prom.PerNodeOptional(context.Background(), valueQuery, ageQuery, []string{"gnb1", "gnb-2", "gnb-3"}, 15)
		if err != nil {
			t.Fatalf("PerNodeOptional failed on empty vectors: %v", err)
		}
		if len(vals) != 0 || len(fresh) != 0 {
			t.Fatalf("expected empty maps, got vals=%v fresh=%v", vals, fresh)
		}
	})
}
