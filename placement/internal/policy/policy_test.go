package policy

import (
	"math"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	s0ReqCPU = 0.5
	s0ReqMem = 256.0 // MiB (same unit as Capacity/Allocated in S0 fixtures)
)

var (
	s0Requests  = map[string]float64{"cpu": s0ReqCPU, "memory": s0ReqMem}
	s0CoreNodes = []string{"core-5g"}
)

// makeS0Nodes builds the heterogeneous S0 node snapshot (with 1 static pod per AN already allocated,
// matching placement_overflow_sim.py / placement_traffic_only_core_inherits.py).
// core-5g already includes its 3 static CN-MEC pods in a_cpu/a_mem.
func makeS0Nodes(q map[string]float64) []Node {
	base := []struct {
		name      string
		cpu, mem  float64
		aCPU, aM  float64
		staticPod int
	}{
		{"core-5g", 24.0, 125700, 12.26, 18744, 0},
		{"gnb1", 4.0, 7940, 1.01, 736, 1},
		{"gnb-2", 24.0, 31260, 3.57, 2848, 1},
		{"gnb-3", 24.0, 31260, 2.27, 1120, 1},
	}
	nodes := make([]Node, 0, len(base))
	for _, b := range base {
		fresh := b.name != "core-5g"
		nodes = append(nodes, Node{
			Name:     b.name,
			Capacity: map[string]float64{"cpu": b.cpu, "memory": b.mem},
			Allocated: map[string]float64{
				"cpu":    b.aCPU + float64(b.staticPod)*s0ReqCPU,
				"memory": b.aM + float64(b.staticPod)*s0ReqMem,
			},
			CPUUtilization: 0.2,
			ArrivalRate:    q[b.name],
			TelemetryFresh: fresh,
			Ready:          true,
		})
	}
	return nodes
}

func withDynamicPods(nodes []Node, counts map[string]int, req map[string]float64) []Node {
	out := nodes
	for name, cnt := range counts {
		for range cnt {
			out = AddNodeAllocation(out, name, req)
		}
	}
	return out
}

func formatCounts(counts map[string]int) [4]int {
	return [4]int{counts["core-5g"], counts["gnb1"], counts["gnb-2"], counts["gnb-3"]}
}

func TestStaticPlacementTableS0(t *testing.T) {
	cases := []struct {
		name string
		q    map[string]float64
		want [4]int // core-5g, gnb1, gnb-2, gnb-3
	}{
		{"uniform 1:1:1", map[string]float64{"gnb1": 1, "gnb-2": 1, "gnb-3": 1}, [4]int{0, 3, 3, 3}},
		{"mobility gnb-2 1:22:1", map[string]float64{"gnb1": 1, "gnb-2": 22, "gnb-3": 1}, [4]int{0, 0, 8, 1}},
		{"mobility gnb-3 1:1:22", map[string]float64{"gnb1": 1, "gnb-2": 1, "gnb-3": 22}, [4]int{0, 0, 1, 8}},
		{"mobility 1:11:12", map[string]float64{"gnb1": 1, "gnb-2": 11, "gnb-3": 12}, [4]int{0, 0, 4, 5}},
		{"hotspot gnb-1 80:10:10", map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}, [4]int{3, 4, 1, 1}},
		{"hotspot gnb-1 95:2.5:2.5", map[string]float64{"gnb1": 95, "gnb-2": 2.5, "gnb-3": 2.5}, [4]int{5, 4, 0, 0}},
		{"hotspot gnb-1 50:25:25", map[string]float64{"gnb1": 50, "gnb-2": 25, "gnb-3": 25}, [4]int{1, 4, 2, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes := makeS0Nodes(tc.q)
			counts := make(map[string]int)
			const R = 9
			for step := range R {
				dest, _, err := ScoreCandidateNode(nodes, s0Requests, counts, R, 0.8, s0CoreNodes, 1.0, "", nil)
				if err != nil {
					t.Fatalf("step %d ScoreCandidateNode failed: %v", step, err)
				}
				if dest == "" {
					t.Fatalf("step %d returned empty destination", step)
				}
				counts[dest]++
				nodes = AddNodeAllocation(nodes, dest, s0Requests)
			}
			if got := formatCounts(counts); got != tc.want {
				t.Fatalf("placement = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeschedulerRoundTripsS0(t *testing.T) {
	for _, thr := range []float64{0.05, 0.10} {
		t.Run("hotspot_0423_to_3411", func(t *testing.T) {
			q := map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}
			counts := map[string]int{"core-5g": 0, "gnb1": 4, "gnb-2": 2, "gnb-3": 3}
			rounds := 0
			for range 10 {
				nodes := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
				cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, thr, nil)
				if err != nil {
					t.Fatalf("thr=%.2f round %d err: %v", thr, rounds, err)
				}
				if cand == nil {
					break
				}
				counts[cand.Source]--
				counts[cand.Destination]++
				rounds++
			}
			want := [4]int{3, 4, 1, 1}
			if got := formatCounts(counts); got != want || rounds != 3 {
				t.Fatalf("thr=%.2f got %v in %d rounds, want %v in 3 rounds", thr, got, rounds, want)
			}
		})

		t.Run("drain_core_3411_to_0333", func(t *testing.T) {
			q := map[string]float64{"gnb1": 10, "gnb-2": 10, "gnb-3": 10}
			counts := map[string]int{"core-5g": 3, "gnb1": 4, "gnb-2": 1, "gnb-3": 1}
			rounds := 0
			for range 10 {
				nodes := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
				cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, thr, nil)
				if err != nil {
					t.Fatalf("thr=%.2f round %d err: %v", thr, rounds, err)
				}
				if cand == nil {
					break
				}
				counts[cand.Source]--
				counts[cand.Destination]++
				rounds++
			}
			want := [4]int{0, 3, 3, 3}
			if got := formatCounts(counts); got != want || rounds != 4 {
				t.Fatalf("thr=%.2f got %v in %d rounds, want %v in 4 rounds", thr, got, rounds, want)
			}
		})
	}
}

func TestDeschedulerNoEvictionStable(t *testing.T) {
	cases := []struct {
		name string
		q    map[string]float64
	}{
		{"40:28:32", map[string]float64{"gnb1": 40, "gnb-2": 28, "gnb-3": 32}},
		{"38:30:32", map[string]float64{"gnb1": 38, "gnb-2": 30, "gnb-3": 32}},
	}
	for _, tc := range cases {
		for _, thr := range []float64{0.05, 0.10} {
			t.Run(tc.name, func(t *testing.T) {
				counts := map[string]int{"core-5g": 0, "gnb1": 3, "gnb-2": 3, "gnb-3": 3}
				nodes := withDynamicPods(makeS0Nodes(tc.q), counts, s0Requests)
				cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, thr, nil)
				if err != nil {
					t.Fatalf("err: %v", err)
				}
				if cand != nil {
					t.Fatalf("thr=%.2f expected no eviction for %s at 0:3:3:3, got %+v", thr, tc.name, cand)
				}
			})
		}
	}
}

func TestCoreNodesAndRANOnly(t *testing.T) {
	t.Run("core_telemetry_empty_with_fresh_ANs_is_valid", func(t *testing.T) {
		q := map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}
		nodes := makeS0Nodes(q)
		// Explicitly ensure core-5g has no fresh telemetry and 0 arrival rate.
		nodes[0].TelemetryFresh = false
		nodes[0].ArrivalRate = 0
		scores, valid, err := RankNodes(nodes, s0Requests, map[string]int{}, 9, s0CoreNodes, 1.0)
		if err != nil {
			t.Fatalf("RankNodes failed: %v", err)
		}
		if !valid {
			t.Fatalf("expected telemetry valid when 3 ANs are fresh and core telemetry is empty")
		}
		if _, ok := scores["core-5g"]; !ok {
			t.Fatalf("expected core-5g score to be computed")
		}
	})

	t.Run("ran_only_with_core_in_nodes_but_not_allowed", func(t *testing.T) {
		q := map[string]float64{"gnb1": 1, "gnb-2": 22, "gnb-3": 1}
		nodes := makeS0Nodes(q)
		allowed := map[string]bool{"gnb1": true, "gnb-2": true, "gnb-3": true}
		counts := make(map[string]int)
		const R = 9
		for range R {
			dest, _, err := ScoreCandidateNode(nodes, s0Requests, counts, R, 0.8, s0CoreNodes, 1.0, "", allowed)
			if err != nil {
				t.Fatalf("ScoreCandidateNode failed: %v", err)
			}
			counts[dest]++
			nodes = AddNodeAllocation(nodes, dest, s0Requests)
		}
		want := [4]int{0, 0, 8, 1}
		if got := formatCounts(counts); got != want {
			t.Fatalf("RAN-only placement = %v, want %v", got, want)
		}
	})

	t.Run("ran_only_without_core_in_nodes", func(t *testing.T) {
		q := map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}
		all := makeS0Nodes(q)
		ranOnly := all[1:] // drop core-5g
		counts := make(map[string]int)
		const R = 9
		for range R {
			dest, _, err := ScoreCandidateNode(ranOnly, s0Requests, counts, R, 0.8, s0CoreNodes, 1.0, "", nil)
			if err != nil {
				t.Fatalf("ScoreCandidateNode failed: %v", err)
			}
			if dest == "core-5g" {
				t.Fatalf("core-5g must not be selected in RAN-only mode")
			}
			counts[dest]++
			ranOnly = AddNodeAllocation(ranOnly, dest, s0Requests)
		}
		if counts["gnb1"] != 4 || counts["core-5g"] != 0 || counts["gnb-2"]+counts["gnb-3"] != 5 {
			t.Fatalf("unexpected RAN-only hotspot counts: %v", counts)
		}
	})
}

func TestExplicitTotalReplicasPod9ToCore(t *testing.T) {
	// Item 3: 50:25:25, Fit_1=4, state 0:4:2:2, R=9 -> 9th pod goes to core-5g.
	q := map[string]float64{"gnb1": 50, "gnb-2": 25, "gnb-3": 25}
	counts := map[string]int{"core-5g": 0, "gnb1": 4, "gnb-2": 2, "gnb-3": 2}
	nodes := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
	dest, _, err := ScoreCandidateNode(nodes, s0Requests, counts, 9, 0.8, s0CoreNodes, 1.0, "", nil)
	if err != nil {
		t.Fatalf("ScoreCandidateNode failed: %v", err)
	}
	if dest != "core-5g" {
		t.Fatalf("9th pod destination = %q, want core-5g", dest)
	}
}

func TestSaturationGuardDoesNotAffectFitOrCoreScore(t *testing.T) {
	// Item 4: turning on saturation guard on gnb1 must not change Fit_1 or S(core-5g).
	q := map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}
	counts := map[string]int{"core-5g": 0, "gnb1": 2, "gnb-2": 1, "gnb-3": 1}
	normal := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
	saturated := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
	for i := range saturated {
		if saturated[i].Name == "gnb1" {
			saturated[i].CPUUtilization = 0.90
		}
	}
	scoresNormal, _, err := RankNodes(normal, s0Requests, counts, 9, s0CoreNodes, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	scoresSat, _, err := RankNodes(saturated, s0Requests, counts, 9, s0CoreNodes, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(scoresNormal["core-5g"]-scoresSat["core-5g"]) > 1e-12 {
		t.Fatalf("saturation guard altered S(core-5g): normal=%.9f saturated=%.9f", scoresNormal["core-5g"], scoresSat["core-5g"])
	}
	if math.Abs(scoresNormal["gnb1"]-scoresSat["gnb1"]) > 1e-12 {
		t.Fatalf("saturation guard altered S(gnb1): normal=%.9f saturated=%.9f", scoresNormal["gnb1"], scoresSat["gnb1"])
	}
	// Hard filter still blocks saturated gnb1 as a destination.
	dest, cands, err := ScoreCandidateNode(saturated, s0Requests, counts, 9, 0.8, s0CoreNodes, 1.0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cands["gnb1"]; ok || dest == "gnb1" {
		t.Fatalf("saturated gnb1 must be filtered out of candidates, dest=%q cands=%v", dest, cands)
	}
}

func TestFitEdgeCasesAndNonPositiveR(t *testing.T) {
	t.Run("negative_free_cpu_clamps_extra_fit_to_zero", func(t *testing.T) {
		nodes := []Node{
			{Name: "core-5g", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, Ready: true},
			{Name: "an1", Capacity: map[string]float64{"cpu": 2, "memory": 10}, Allocated: map[string]float64{"cpu": 3, "memory": 1}, ArrivalRate: 90, TelemetryFresh: true, Ready: true},
			{Name: "an2", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
		}
		counts := map[string]int{"an1": 2}
		scores, valid, err := RankNodes(nodes, map[string]float64{"cpu": 1, "memory": 1}, counts, 4, s0CoreNodes, 1.0)
		if err != nil || !valid {
			t.Fatalf("valid=%v err=%v", valid, err)
		}
		// Fit_an1 = 2 + max(0, -1) = 2; unmet_an1 = 0.9 - 2/4 = 0.4.
		if math.Abs(scores["core-5g"]-0.4) > 1e-9 {
			t.Fatalf("S(core-5g) = %.9f, want 0.4", scores["core-5g"])
		}
	})

	t.Run("fit_greater_than_R_clamps_unmet_to_zero", func(t *testing.T) {
		nodes := makeS0Nodes(map[string]float64{"gnb1": 10, "gnb-2": 10, "gnb-3": 10})
		scores, valid, err := RankNodes(nodes, s0Requests, map[string]int{}, 3, s0CoreNodes, 1.0)
		if err != nil || !valid {
			t.Fatalf("valid=%v err=%v", valid, err)
		}
		if scores["core-5g"] != 0 {
			t.Fatalf("S(core-5g) = %.9f, want 0", scores["core-5g"])
		}
	})

	t.Run("req_zero_cpu_uses_memory_only", func(t *testing.T) {
		nodes := []Node{
			{Name: "core-5g", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, Ready: true},
			// FreeCPU=0, FreeMem=2 -> with req=(0,1), extraFit=2, Fit=2, unmet=1.0 - 2/4 = 0.5
			{Name: "an1", Capacity: map[string]float64{"cpu": 1, "memory": 2}, Allocated: map[string]float64{"cpu": 1, "memory": 0}, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
		}
		scores, valid, err := RankNodes(nodes, map[string]float64{"cpu": 0, "memory": 1}, map[string]int{}, 4, s0CoreNodes, 1.0)
		if err != nil || !valid {
			t.Fatalf("valid=%v err=%v", valid, err)
		}
		if math.Abs(scores["core-5g"]-0.5) > 1e-9 {
			t.Fatalf("S(core-5g) = %.9f, want 0.5", scores["core-5g"])
		}
	})

	t.Run("req_zero_memory_uses_cpu_only", func(t *testing.T) {
		nodes := []Node{
			{Name: "core-5g", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, Ready: true},
			// FreeCPU=2, FreeMem=0 -> with req=(1,0), extraFit=2, Fit=2, unmet=1.0 - 2/4 = 0.5
			{Name: "an1", Capacity: map[string]float64{"cpu": 2, "memory": 1}, Allocated: map[string]float64{"cpu": 0, "memory": 1}, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
		}
		scores, valid, err := RankNodes(nodes, map[string]float64{"cpu": 1, "memory": 0}, map[string]int{}, 4, s0CoreNodes, 1.0)
		if err != nil || !valid {
			t.Fatalf("valid=%v err=%v", valid, err)
		}
		if math.Abs(scores["core-5g"]-0.5) > 1e-9 {
			t.Fatalf("S(core-5g) = %.9f, want 0.5", scores["core-5g"])
		}
	})

	t.Run("req_zero_both_unconstrained_an_unmet_zero", func(t *testing.T) {
		nodes := []Node{
			{Name: "core-5g", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, Ready: true},
			{Name: "an1", Capacity: map[string]float64{"cpu": 1, "memory": 1}, Allocated: map[string]float64{"cpu": 1, "memory": 1}, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
		}
		scores, valid, err := RankNodes(nodes, map[string]float64{"cpu": 0, "memory": 0}, map[string]int{}, 4, s0CoreNodes, 1.0)
		if err != nil || !valid {
			t.Fatalf("valid=%v err=%v", valid, err)
		}
		if scores["core-5g"] != 0 {
			t.Fatalf("S(core-5g) = %.9f, want 0 (unconstrained AN)", scores["core-5g"])
		}
		if scores["an1"] != 1.0 {
			t.Fatalf("S(an1) = %.9f, want 1.0", scores["an1"])
		}
		dest, _, err := ScoreCandidateNode(nodes, map[string]float64{"cpu": 0, "memory": 0}, map[string]int{}, 4, 0.8, s0CoreNodes, 1.0, "", nil)
		if err != nil || dest != "an1" {
			t.Fatalf("expected pod to go to an1 for Req=(0,0), got dest=%q err=%v", dest, err)
		}
	})

	t.Run("R_non_positive_returns_empty_without_panic", func(t *testing.T) {
		nodes := makeS0Nodes(map[string]float64{"gnb1": 10, "gnb-2": 10, "gnb-3": 10})
		for _, r := range []int{0, -3} {
			scores, valid, err := RankNodes(nodes, s0Requests, map[string]int{}, r, s0CoreNodes, 1.0)
			if err != nil || valid || len(scores) != 0 {
				t.Fatalf("R=%d got scores=%v valid=%v err=%v, want empty/false/nil", r, scores, valid, err)
			}
		}
	})
}

func TestInvalidTelemetryFallbackAndDeschedulerNoop(t *testing.T) {
	t.Run("total_missing_telemetry_initial_replicas_never_go_to_core", func(t *testing.T) {
		nodes := makeS0Nodes(map[string]float64{})
		for i := range nodes {
			nodes[i].TelemetryFresh = false
		}
		counts := make(map[string]int)
		for range 3 {
			dest, cands, err := ScoreCandidateNode(nodes, s0Requests, counts, 3, 0.8, s0CoreNodes, 1.0, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := cands["core-5g"]; ok || dest == "core-5g" {
				t.Fatalf("core-5g must be excluded on missing telemetry, dest=%q cands=%v", dest, cands)
			}
			counts[dest]++
			nodes = AddNodeAllocation(nodes, dest, s0Requests)
		}
		if got := formatCounts(counts); got != [4]int{0, 1, 1, 1} {
			t.Fatalf("initial placement without telemetry = %v, want [0 1 1 1]", got)
		}
		cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.05, nil)
		if err != nil || cand != nil {
			t.Fatalf("expected descheduler noop on missing telemetry, got cand=%+v err=%v", cand, err)
		}
	})

	t.Run("partial_missing_0_50_50_places_on_an1_via_neg_r_over_R", func(t *testing.T) {
		nodes := makeS0Nodes(map[string]float64{"gnb1": 0, "gnb-2": 50, "gnb-3": 50})
		// Mark gnb1 telemetry missing/stale.
		for i := range nodes {
			if nodes[i].Name == "gnb1" {
				nodes[i].TelemetryFresh = false
			}
		}
		// Start from 0:0:1:1 so gnb1 has r=0 while gnb-2 and gnb-3 have r=1.
		counts := map[string]int{"core-5g": 0, "gnb1": 0, "gnb-2": 1, "gnb-3": 1}
		nodes = withDynamicPods(nodes, counts, s0Requests)
		dest, cands, err := ScoreCandidateNode(nodes, s0Requests, counts, 3, 0.8, s0CoreNodes, 1.0, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := cands["core-5g"]; ok {
			t.Fatalf("core-5g must be excluded on partial telemetry")
		}
		if dest != "gnb1" {
			t.Fatalf("expected pod to go to gnb1 via -r_i/R, got %q (cands=%v)", dest, cands)
		}
		cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.05, nil)
		if err != nil || cand != nil {
			t.Fatalf("expected descheduler noop on partial telemetry, got cand=%+v err=%v", cand, err)
		}
	})

	t.Run("below_q_min_0_0p2_0_places_on_an1_via_neg_r_over_R", func(t *testing.T) {
		nodes := makeS0Nodes(map[string]float64{"gnb1": 0, "gnb-2": 0.2, "gnb-3": 0})
		counts := map[string]int{"core-5g": 0, "gnb1": 0, "gnb-2": 1, "gnb-3": 1}
		nodes = withDynamicPods(nodes, counts, s0Requests)
		dest, cands, err := ScoreCandidateNode(nodes, s0Requests, counts, 3, 0.8, s0CoreNodes, 1.0, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := cands["core-5g"]; ok {
			t.Fatalf("core-5g must be excluded when sum(q) < q_min")
		}
		if dest != "gnb1" {
			t.Fatalf("expected pod to go to gnb1 via -r_i/R when sum(q) < q_min, got %q (cands=%v)", dest, cands)
		}
		cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.05, nil)
		if err != nil || cand != nil {
			t.Fatalf("expected descheduler noop when sum(q) < q_min, got cand=%+v err=%v", cand, err)
		}
	})
}

func TestRankNodesScoresInfeasibleNodes(t *testing.T) {
	// Item 7: RankNodes fills scores for all ANs (and core) regardless of Ready/saturation/capacity.
	q := map[string]float64{"gnb1": 80, "gnb-2": 10, "gnb-3": 10}
	nodes := makeS0Nodes(q)
	for i := range nodes {
		if nodes[i].Name == "gnb1" {
			nodes[i].Ready = false
		}
		if nodes[i].Name == "gnb-2" {
			nodes[i].CPUUtilization = 0.95
		}
	}
	scores, valid, err := RankNodes(nodes, s0Requests, map[string]int{}, 9, s0CoreNodes, 1.0)
	if err != nil || !valid {
		t.Fatalf("valid=%v err=%v", valid, err)
	}
	for _, name := range []string{"core-5g", "gnb1", "gnb-2", "gnb-3"} {
		if _, ok := scores[name]; !ok {
			t.Fatalf("expected RankNodes to score infeasible node %q, got %v", name, scores)
		}
	}
	dest, cands, err := ScoreCandidateNode(nodes, s0Requests, map[string]int{}, 9, 0.8, s0CoreNodes, 1.0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cands["gnb1"]; ok {
		t.Fatalf("not-Ready gnb1 must not be in feasible candidates")
	}
	if _, ok := cands["gnb-2"]; ok {
		t.Fatalf("saturated gnb-2 must not be in feasible candidates")
	}
	if dest != "core-5g" {
		t.Fatalf("expected core-5g (unmet=0.356 > gnb-3=0.1), got %q", dest)
	}
}

func TestDeschedulerSubtractAndSaturatedSource(t *testing.T) {
	t.Run("subtract_prevents_false_eviction_R5_48_51_1", func(t *testing.T) {
		// Item 8(a): R=5, q=48:51:1, Fit_1=3, Fit_2=2, Fit_3>=5, state 0:3:2:0 (CN:AN1:AN2:AN3).
		// With SubtractNodeAllocation(AN1), delta = +0.03 < 0.05 -> nil at 0.05 and 0.10.
		// Without SubtractNodeAllocation, Fit_1 would drop to 2, delta = +0.11 -> false eviction.
		req := map[string]float64{"cpu": 1, "memory": 1}
		nodes := []Node{
			{Name: "core-5g", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, Ready: true},
			{Name: "an1", Capacity: map[string]float64{"cpu": 3, "memory": 10}, Allocated: map[string]float64{"cpu": 3, "memory": 3}, ArrivalRate: 48, TelemetryFresh: true, Ready: true},
			{Name: "an2", Capacity: map[string]float64{"cpu": 2, "memory": 10}, Allocated: map[string]float64{"cpu": 2, "memory": 2}, ArrivalRate: 51, TelemetryFresh: true, Ready: true},
			{Name: "an3", Capacity: map[string]float64{"cpu": 10, "memory": 10}, Allocated: map[string]float64{}, ArrivalRate: 1, TelemetryFresh: true, Ready: true},
		}
		counts := map[string]int{"core-5g": 0, "an1": 3, "an2": 2, "an3": 0}
		for _, thr := range []float64{0.05, 0.10} {
			cand, err := SelectDescheduleCandidate(nodes, req, counts, 0.8, s0CoreNodes, 1.0, thr, nil)
			if err != nil {
				t.Fatalf("thr=%.2f err: %v", thr, err)
			}
			if cand != nil {
				t.Fatalf("thr=%.2f expected nil (delta +0.03), got %+v", thr, cand)
			}
		}
	})

	t.Run("saturated_source_still_evicted_0081_q1_1_22", func(t *testing.T) {
		// Item 8(b): R=9, state 0:0:8:1, q=1:1:22, gnb-2 actual CPU above saturation guard -> evicts gnb-2 -> gnb-3.
		q := map[string]float64{"gnb1": 1, "gnb-2": 1, "gnb-3": 22}
		counts := map[string]int{"core-5g": 0, "gnb1": 0, "gnb-2": 8, "gnb-3": 1}
		nodes := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
		for i := range nodes {
			if nodes[i].Name == "gnb-2" {
				nodes[i].CPUUtilization = 0.90
			}
		}
		cand, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.05, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cand == nil || cand.Source != "gnb-2" || cand.Destination != "gnb-3" {
			t.Fatalf("expected eviction gnb-2 -> gnb-3 when gnb-2 is saturated, got %+v", cand)
		}
	})
}

func TestDeschedulerMinImprovementThreshold(t *testing.T) {
	// Item 10: R=9, q=1:22:1, state 0:1:7:1 (delta = +7/72 = +0.097222...).
	// Uses gnb-1 (lexicographically before gnb-3) so equal-delta tie-break selects gnb-1 -> gnb-2.
	nodes := []Node{
		{Name: "core-5g", Capacity: map[string]float64{"cpu": 24, "memory": 125700}, Allocated: map[string]float64{"cpu": 12.26, "memory": 18744}, CPUUtilization: 0.2, Ready: true},
		{Name: "gnb-1", Capacity: map[string]float64{"cpu": 4, "memory": 7940}, Allocated: map[string]float64{"cpu": 1.51, "memory": 992}, CPUUtilization: 0.2, ArrivalRate: 1, TelemetryFresh: true, Ready: true},
		{Name: "gnb-2", Capacity: map[string]float64{"cpu": 24, "memory": 31260}, Allocated: map[string]float64{"cpu": 4.07, "memory": 3104}, CPUUtilization: 0.2, ArrivalRate: 22, TelemetryFresh: true, Ready: true},
		{Name: "gnb-3", Capacity: map[string]float64{"cpu": 24, "memory": 31260}, Allocated: map[string]float64{"cpu": 2.77, "memory": 1376}, CPUUtilization: 0.2, ArrivalRate: 1, TelemetryFresh: true, Ready: true},
	}
	counts := map[string]int{"core-5g": 0, "gnb-1": 1, "gnb-2": 7, "gnb-3": 1}
	nodes = withDynamicPods(nodes, counts, s0Requests)

	cand05, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.05, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cand05 == nil || cand05.Source != "gnb-1" || cand05.Destination != "gnb-2" {
		t.Fatalf("at 0.05 expected gnb-1 -> gnb-2, got %+v", cand05)
	}
	if math.Abs(cand05.Delta-7.0/72.0) > 1e-9 {
		t.Fatalf("delta = %.9f, want %.9f", cand05.Delta, 7.0/72.0)
	}

	cand10, err := SelectDescheduleCandidate(nodes, s0Requests, counts, 0.8, s0CoreNodes, 1.0, 0.10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cand10 != nil {
		t.Fatalf("at 0.10 expected nil, got %+v", cand10)
	}
}

func TestSchedulerTieBreakFreeCPUThenName(t *testing.T) {
	t.Run("uniform_1_1_1_remainder_avoids_4core_gnb1", func(t *testing.T) {
		q := map[string]float64{"gnb1": 10, "gnb-2": 10, "gnb-3": 10}
		for _, R := range []int{4, 7, 10} {
			per := R / 3
			counts := map[string]int{"core-5g": 0, "gnb1": per, "gnb-2": per, "gnb-3": per}
			nodes := withDynamicPods(makeS0Nodes(q), counts, s0Requests)
			dest, _, err := ScoreCandidateNode(nodes, s0Requests, counts, R, 0.8, s0CoreNodes, 1.0, "", nil)
			if err != nil {
				t.Fatalf("R=%d err: %v", R, err)
			}
			if dest == "gnb1" {
				t.Fatalf("R=%d remainder pod must not fall to 4-core gnb1 by name, got %q", R, dest)
			}
			if dest != "gnb-3" {
				t.Fatalf("R=%d expected highest-FreeCPU gnb-3, got %q", R, dest)
			}
		}
	})

	t.Run("equal_free_cpu_breaks_tie_by_name_asc", func(t *testing.T) {
		nodes := []Node{
			{Name: "gnb-3", Capacity: map[string]float64{"cpu": 24, "memory": 32000}, Allocated: map[string]float64{"cpu": 4, "memory": 4000}, CPUUtilization: 0.2, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
			{Name: "gnb-2", Capacity: map[string]float64{"cpu": 24, "memory": 32000}, Allocated: map[string]float64{"cpu": 4, "memory": 4000}, CPUUtilization: 0.2, ArrivalRate: 10, TelemetryFresh: true, Ready: true},
		}
		dest, _, err := ScoreCandidateNode(nodes, s0Requests, map[string]int{}, 3, 0.8, s0CoreNodes, 1.0, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if dest != "gnb-2" {
			t.Fatalf("equal FreeCPU tie-break = %q, want gnb-2", dest)
		}
	})
}

func TestPodRequestsAndSelectorMatches(t *testing.T) {
	spec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			}}},
		},
		InitContainers: []corev1.Container{
			{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("2"),
			}}},
		},
		Overhead: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("100m"),
		},
	}
	reqs, err := PodRequests(spec)
	if err != nil {
		t.Fatalf("PodRequests failed: %v", err)
	}
	if math.Abs(reqs["cpu"]-2.1) > 1e-6 {
		t.Fatalf("cpu = %v, want 2.1", reqs["cpu"])
	}

	sel := &metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "pedestrian"},
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"edge", "core"}},
		},
	}
	ok, err := SelectorMatches(sel, map[string]string{"app": "pedestrian", "tier": "edge"})
	if err != nil || !ok {
		t.Fatalf("expected selector match, ok=%v err=%v", ok, err)
	}
	ok, err = SelectorMatches(sel, map[string]string{"app": "other", "tier": "edge"})
	if err != nil || ok {
		t.Fatalf("expected selector mismatch, ok=%v err=%v", ok, err)
	}
}

func TestPodFitsNodeConstraints(t *testing.T) {
	nodeA := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "edge-1",
			Labels: map[string]string{"zone": "mec-a", "kubernetes.io/hostname": "edge-1"},
		},
		Spec: corev1.NodeSpec{
			Taints: []corev1.Taint{
				{Key: "dedicated", Value: "gpu", Effect: corev1.TaintEffectNoSchedule},
			},
		},
	}
	nodeB := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "core-1",
			Labels: map[string]string{"zone": "core", "kubernetes.io/hostname": "core-1"},
		},
	}

	spec := corev1.PodSpec{
		NodeSelector: map[string]string{"zone": "mec-a"},
		Affinity: &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{
							MatchFields: []corev1.NodeSelectorRequirement{
								{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"edge-1", "core-1"}},
							},
						},
					},
				},
			},
		},
		Tolerations: []corev1.Toleration{
			{Key: "dedicated", Operator: corev1.TolerationOpEqual, Value: "gpu", Effect: corev1.TaintEffectNoSchedule},
		},
	}

	if ok, err := PodFitsNodeConstraints(spec, nodeA); err != nil || !ok {
		t.Fatalf("expected nodeA to fit, ok=%v err=%v", ok, err)
	}
	if ok, err := PodFitsNodeConstraints(spec, nodeB); err != nil || ok {
		t.Fatalf("expected nodeB to be rejected by nodeSelector, ok=%v err=%v", ok, err)
	}

	noTolSpec := spec
	noTolSpec.Tolerations = nil
	if ok, err := PodFitsNodeConstraints(noTolSpec, nodeA); err != nil || ok {
		t.Fatalf("expected untolerated taint to reject nodeA, ok=%v err=%v", ok, err)
	}

	badSpec := corev1.PodSpec{
		Affinity: &corev1.Affinity{
			PodAntiAffinity: &corev1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "kubernetes.io/hostname"}},
			},
		},
	}
	if _, err := PodFitsNodeConstraints(badSpec, nodeA); err == nil {
		t.Fatalf("expected error for unsupported podAntiAffinity")
	}

	emptyTermSpec := corev1.PodSpec{
		Affinity: &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{{}},
				},
			},
		},
	}
	if ok, err := PodFitsNodeConstraints(emptyTermSpec, nodeA); err != nil || ok {
		t.Fatalf("expected empty nodeSelectorTerm to match no nodes, ok=%v err=%v", ok, err)
	}

	mixedTermSpec := corev1.PodSpec{
		Tolerations: spec.Tolerations,
		Affinity: &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{},
						{
							MatchFields: []corev1.NodeSelectorRequirement{
								{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"edge-1"}},
							},
						},
					},
				},
			},
		},
	}
	if ok, err := PodFitsNodeConstraints(mixedTermSpec, nodeA); err != nil || !ok {
		t.Fatalf("expected mixed nodeSelectorTerms to match edge-1, ok=%v err=%v", ok, err)
	}
	if ok, err := PodFitsNodeConstraints(mixedTermSpec, nodeB); err != nil || ok {
		t.Fatalf("expected mixed nodeSelectorTerms to reject core-1, ok=%v err=%v", ok, err)
	}
}
