package policy

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Node holds snapshot capacity, allocated resources, and telemetry for placement scoring.
type Node struct {
	Name           string
	Capacity       map[string]float64
	Allocated      map[string]float64
	CPUUtilization float64
	ArrivalRate    float64
	TelemetryFresh bool
	Ready          bool
}

func cloneNodeWithDelta(node Node, requests map[string]float64) Node {
	alloc := make(map[string]float64, len(node.Allocated)+len(requests))
	for k, v := range node.Allocated {
		alloc[k] = v
	}
	for k, req := range requests {
		v := alloc[k] + req
		if v < 0 {
			v = 0
		}
		alloc[k] = v
	}
	node.Allocated = alloc
	return node
}

// AddNodeAllocation returns a new slice with requests added to nodeName's allocated resources.
func AddNodeAllocation(nodes []Node, nodeName string, requests map[string]float64) []Node {
	out := make([]Node, len(nodes))
	for i, n := range nodes {
		if n.Name == nodeName {
			out[i] = cloneNodeWithDelta(n, requests)
		} else {
			out[i] = n
		}
	}
	return out
}

// SubtractNodeAllocation returns a new slice with requests subtracted from nodeName's allocated resources.
func SubtractNodeAllocation(nodes []Node, nodeName string, requests map[string]float64) []Node {
	neg := make(map[string]float64, len(requests))
	for k, v := range requests {
		neg[k] = -v
	}
	return AddNodeAllocation(nodes, nodeName, neg)
}

func finiteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func freeCPU(n Node) float64 {
	return n.Capacity["cpu"] - n.Allocated["cpu"]
}

func additionalFit(n Node, reqCPU, reqMem float64) int {
	const eps = 1e-9
	var extra int
	switch {
	case reqCPU > 0 && reqMem > 0:
		freeC := n.Capacity["cpu"] - n.Allocated["cpu"]
		freeM := n.Capacity["memory"] - n.Allocated["memory"]
		cpuFit := 0
		if freeC > 0 {
			cpuFit = int(math.Floor(freeC/reqCPU + eps))
		}
		memFit := 0
		if freeM > 0 {
			memFit = int(math.Floor(freeM/reqMem + eps))
		}
		extra = min(cpuFit, memFit)
	case reqCPU > 0:
		freeC := n.Capacity["cpu"] - n.Allocated["cpu"]
		if freeC > 0 {
			extra = int(math.Floor(freeC/reqCPU + eps))
		}
	case reqMem > 0:
		freeM := n.Capacity["memory"] - n.Allocated["memory"]
		if freeM > 0 {
			extra = int(math.Floor(freeM/reqMem + eps))
		}
	}
	if extra < 0 {
		return 0
	}
	return extra
}

// RankNodes computes traffic-only placement scores with core unmet-demand inheritance:
//
//	AN i : S(i)  = q_i/sum(q) - r_i/R
//	Fit_i        = r_i + max(0, min(floor(FreeCPU_i/ReqCPU), floor(FreeRAM_i/ReqRAM)))
//	core : S(CN) = sum_i max(0, q_i/sum(q) - Fit_i/R) - r_CN/R
//
// Scores are populated for every AN (and every core node when telemetry is valid) regardless of
// feasibility filters (Ready, request headroom, CPU saturation guard, allowed).
// When telemetry is invalid (sum(q) < qMin or any non-core node lacks a fresh sample),
// core nodes are omitted and ANs are scored as -r_i/R.
func RankNodes(nodes []Node, requests map[string]float64, podCounts map[string]int, totalReplicas int, coreNodes []string, qMin float64) (map[string]float64, bool, error) {
	if len(nodes) == 0 || len(requests) == 0 {
		return nil, false, fmt.Errorf("missing node or request data")
	}
	for k, v := range requests {
		if !finiteNonNeg(v) {
			return nil, false, fmt.Errorf("invalid request for %s", k)
		}
	}
	if !finiteNonNeg(qMin) {
		return nil, false, fmt.Errorf("invalid q_min")
	}

	coreSet := make(map[string]bool, len(coreNodes))
	for _, name := range coreNodes {
		coreSet[name] = true
	}

	totalArrival := 0.0
	allANFresh := true
	hasAN := false
	for _, n := range nodes {
		if math.IsNaN(n.CPUUtilization) || math.IsInf(n.CPUUtilization, 0) || n.CPUUtilization < 0 || n.CPUUtilization > 1 {
			return nil, false, fmt.Errorf("invalid CPU utilization for node %s", n.Name)
		}
		if !finiteNonNeg(n.ArrivalRate) {
			return nil, false, fmt.Errorf("invalid arrival rate for node %s", n.Name)
		}
		for _, m := range []map[string]float64{n.Capacity, n.Allocated} {
			for k, v := range m {
				if !finiteNonNeg(v) {
					return nil, false, fmt.Errorf("invalid resource quantity %s on node %s", k, n.Name)
				}
			}
		}
		if coreSet[n.Name] {
			continue
		}
		hasAN = true
		if !n.TelemetryFresh {
			allANFresh = false
		}
		totalArrival += n.ArrivalRate
	}
	if math.IsNaN(totalArrival) || math.IsInf(totalArrival, 0) {
		return nil, false, fmt.Errorf("invalid total arrival rate")
	}
	if totalReplicas <= 0 {
		return map[string]float64{}, false, nil
	}

	rTotal := float64(totalReplicas)
	telemetryValid := hasAN && allANFresh && totalArrival >= qMin && totalArrival > 0

	scores := make(map[string]float64, len(nodes))
	if !telemetryValid {
		for _, n := range nodes {
			if coreSet[n.Name] {
				continue
			}
			scores[n.Name] = -float64(podCounts[n.Name]) / rTotal
		}
		return scores, false, nil
	}

	reqCPU := requests["cpu"]
	reqMem := requests["memory"]
	unmet := 0.0
	if reqCPU > 0 || reqMem > 0 {
		for _, n := range nodes {
			if coreSet[n.Name] {
				continue
			}
			fit := float64(podCounts[n.Name] + additionalFit(n, reqCPU, reqMem))
			deficit := n.ArrivalRate/totalArrival - fit/rTotal
			if deficit > 0 {
				unmet += deficit
			}
		}
	}

	for _, n := range nodes {
		if coreSet[n.Name] {
			scores[n.Name] = unmet - float64(podCounts[n.Name])/rTotal
		} else {
			scores[n.Name] = n.ArrivalRate/totalArrival - float64(podCounts[n.Name])/rTotal
		}
	}
	return scores, true, nil
}

// pickBestNode selects the argmax node among candidates: highest score, then highest FreeCPU, then name ascending.
func pickBestNode(candidates []Node, scores map[string]float64) string {
	bestName := ""
	bestScore := math.Inf(-1)
	bestFreeCPU := math.Inf(-1)
	for _, n := range candidates {
		score, ok := scores[n.Name]
		if !ok {
			continue
		}
		fc := freeCPU(n)
		if bestName == "" ||
			score > bestScore ||
			(score == bestScore && (fc > bestFreeCPU || (fc == bestFreeCPU && n.Name < bestName))) {
			bestName = n.Name
			bestScore = score
			bestFreeCPU = fc
		}
	}
	return bestName
}

func pickFeasibleDestination(nodes []Node, ranked map[string]float64, requests map[string]float64, saturation float64, exclude string, allowed map[string]bool) (string, map[string]float64) {
	candidates := make(map[string]float64)
	feasible := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		if n.Name == exclude || (allowed != nil && !allowed[n.Name]) || !n.Ready || n.CPUUtilization >= saturation {
			continue
		}
		score, ok := ranked[n.Name]
		if !ok {
			continue
		}
		fits := true
		for key, req := range requests {
			if req > 0 && n.Capacity[key]-n.Allocated[key]+1e-9 < req {
				fits = false
				break
			}
		}
		if !fits {
			continue
		}
		candidates[n.Name] = score
		feasible = append(feasible, n)
	}
	if len(feasible) == 0 {
		return "", candidates
	}
	return pickBestNode(feasible, candidates), candidates
}

// ScoreCandidateNode ranks all nodes once, filters feasible destinations (Ready, CPU saturation guard,
// request headroom, exclude, allowed), and returns the argmax placement node.
func ScoreCandidateNode(nodes []Node, requests map[string]float64, podCounts map[string]int, totalReplicas int, saturation float64, coreNodes []string, qMin float64, exclude string, allowed map[string]bool) (string, map[string]float64, error) {
	if math.IsNaN(saturation) || math.IsInf(saturation, 0) || saturation <= 0 || saturation > 1 {
		return "", nil, fmt.Errorf("invalid cpu saturation")
	}
	ranked, _, err := RankNodes(nodes, requests, podCounts, totalReplicas, coreNodes, qMin)
	if err != nil {
		return "", nil, err
	}
	best, candidates := pickFeasibleDestination(nodes, ranked, requests, saturation, exclude, allowed)
	return best, candidates, nil
}

// DescheduleCandidate identifies the bound source node with maximum positive improvement delta.
type DescheduleCandidate struct {
	Source           string
	Destination      string
	Delta            float64
	SourceScore      float64
	DestinationScore float64
}

// SelectDescheduleCandidate predicts each source pod's replacement placement on a post-removal snapshot
// (with the source pod's allocation subtracted and its count decremented while keeping R unchanged)
// and returns the highest-delta eviction meeting minImprovement. Returns nil when telemetry is invalid.
func SelectDescheduleCandidate(nodes []Node, requests map[string]float64, counts map[string]int, saturation float64, coreNodes []string, qMin, minImprovement float64, allowed map[string]bool) (*DescheduleCandidate, error) {
	if math.IsNaN(saturation) || math.IsInf(saturation, 0) || saturation <= 0 || saturation > 1 {
		return nil, fmt.Errorf("invalid cpu saturation")
	}
	if !finiteNonNeg(minImprovement) {
		return nil, fmt.Errorf("invalid min_improvement")
	}
	var occupied []string
	totalPods := 0
	for name, count := range counts {
		if count > 0 {
			occupied = append(occupied, name)
			totalPods += count
		}
	}
	sort.Strings(occupied)

	_, telemetryValid, err := RankNodes(nodes, requests, counts, totalPods, coreNodes, qMin)
	if err != nil {
		return nil, err
	}
	if totalPods <= 0 || !telemetryValid {
		return nil, nil
	}

	var best *DescheduleCandidate
	for _, source := range occupied {
		postCounts := make(map[string]int, len(counts))
		for name, count := range counts {
			if name == source {
				count--
			}
			if count > 0 {
				postCounts[name] = count
			}
		}
		placementNodes := SubtractNodeAllocation(nodes, source, requests)
		postRanked, postValid, err := RankNodes(placementNodes, requests, postCounts, totalPods, coreNodes, qMin)
		if err != nil {
			return nil, err
		}
		if !postValid {
			continue
		}
		sourceScore := math.Inf(-1)
		if score, ok := postRanked[source]; ok {
			sourceScore = score
		}
		dest, _ := pickFeasibleDestination(placementNodes, postRanked, requests, saturation, "", allowed)
		if dest == "" || dest == source {
			continue
		}
		destScore := postRanked[dest]
		delta := destScore - sourceScore
		if delta < minImprovement {
			continue
		}
		if best == nil || delta > best.Delta ||
			(delta == best.Delta && (source < best.Source || (source == best.Source && dest < best.Destination))) {
			best = &DescheduleCandidate{
				Source:           source,
				Destination:      dest,
				Delta:            delta,
				SourceScore:      sourceScore,
				DestinationScore: destScore,
			}
		}
	}
	return best, nil
}

func matchNodeSelectorRequirement(req corev1.NodeSelectorRequirement, val string, exists bool) (bool, error) {
	inValues := false
	for _, v := range req.Values {
		if v == val {
			inValues = true
			break
		}
	}
	switch req.Operator {
	case corev1.NodeSelectorOpIn:
		return exists && inValues, nil
	case corev1.NodeSelectorOpNotIn:
		return !exists || !inValues, nil
	case corev1.NodeSelectorOpExists:
		return exists, nil
	case corev1.NodeSelectorOpDoesNotExist:
		return !exists, nil
	case corev1.NodeSelectorOpGt, corev1.NodeSelectorOpLt:
		if !exists || len(req.Values) != 1 {
			return false, nil
		}
		lhs, err1 := strconv.ParseInt(val, 10, 64)
		rhs, err2 := strconv.ParseInt(req.Values[0], 10, 64)
		if err1 != nil || err2 != nil {
			return false, nil
		}
		if req.Operator == corev1.NodeSelectorOpGt {
			return lhs > rhs, nil
		}
		return lhs < rhs, nil
	default:
		return false, fmt.Errorf("unknown nodeSelector operator %q", req.Operator)
	}
}

func toleratesTaint(tolerations []corev1.Toleration, taint corev1.Taint) bool {
	for _, tol := range tolerations {
		if tol.Effect != "" && tol.Effect != taint.Effect {
			continue
		}
		if tol.Key == "" && tol.Operator == corev1.TolerationOpExists {
			return true
		}
		if tol.Key != taint.Key {
			continue
		}
		if tol.Operator == corev1.TolerationOpExists {
			return true
		}
		if (tol.Operator == "" || tol.Operator == corev1.TolerationOpEqual) && tol.Value == taint.Value {
			return true
		}
	}
	return false
}

// PodFitsNodeConstraints verifies nodeSelector, required nodeAffinity, and taints/tolerations,
// failing closed on unsupported hard constraints such as podAffinity, podAntiAffinity, or topologySpreadConstraints.
func PodFitsNodeConstraints(spec corev1.PodSpec, node *corev1.Node) (bool, error) {
	if node == nil {
		return false, nil
	}
	for _, c := range spec.TopologySpreadConstraints {
		if c.WhenUnsatisfiable == corev1.DoNotSchedule {
			return false, fmt.Errorf("hard topologySpreadConstraints are not supported by mec-placement-scheduler")
		}
	}
	for k, v := range spec.NodeSelector {
		if node.Labels[k] != v {
			return false, nil
		}
	}
	if spec.Affinity != nil {
		if spec.Affinity.PodAffinity != nil || spec.Affinity.PodAntiAffinity != nil {
			return false, fmt.Errorf("podAffinity and podAntiAffinity are not supported by mec-placement-scheduler")
		}
		if na := spec.Affinity.NodeAffinity; na != nil && na.RequiredDuringSchedulingIgnoredDuringExecution != nil {
			terms := na.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
			if len(terms) == 0 {
				return false, nil
			}
			termMatched := false
			for _, term := range terms {
				// Kubernetes defines an empty NodeSelectorTerm as matching no nodes.
				if len(term.MatchExpressions) == 0 && len(term.MatchFields) == 0 {
					continue
				}
				allOK := true
				for _, expr := range term.MatchExpressions {
					val, exists := node.Labels[expr.Key]
					ok, err := matchNodeSelectorRequirement(expr, val, exists)
					if err != nil {
						return false, err
					}
					if !ok {
						allOK = false
						break
					}
				}
				if !allOK {
					continue
				}
				for _, field := range term.MatchFields {
					if field.Key != "metadata.name" {
						return false, fmt.Errorf("unsupported nodeAffinity matchFields key %q", field.Key)
					}
					ok, err := matchNodeSelectorRequirement(field, node.Name, true)
					if err != nil {
						return false, err
					}
					if !ok {
						allOK = false
						break
					}
				}
				if allOK {
					termMatched = true
					break
				}
			}
			if !termMatched {
				return false, nil
			}
		}
	}
	for _, taint := range node.Spec.Taints {
		if taint.Effect == corev1.TaintEffectNoSchedule || taint.Effect == corev1.TaintEffectNoExecute {
			if !toleratesTaint(spec.Tolerations, taint) {
				return false, nil
			}
		}
	}
	return true, nil
}

// PodRequests computes Kubernetes scheduler request accounting (container sum, max with init containers, plus overhead).
func PodRequests(spec corev1.PodSpec) (map[string]float64, error) {
	if spec.Resources != nil {
		return nil, fmt.Errorf("pod-level resources are not supported for request accounting")
	}
	total := make(map[string]float64)
	for _, c := range spec.Containers {
		for k, q := range c.Resources.Requests {
			total[string(k)] += q.AsApproximateFloat64()
		}
	}
	for _, ic := range spec.InitContainers {
		if ic.RestartPolicy != nil && *ic.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			return nil, fmt.Errorf("restartable init containers are not supported for request accounting")
		}
		for k, q := range ic.Resources.Requests {
			key := string(k)
			val := q.AsApproximateFloat64()
			if val > total[key] {
				total[key] = val
			}
		}
	}
	for k, q := range spec.Overhead {
		total[string(k)] += q.AsApproximateFloat64()
	}
	return total, nil
}

// SelectorMatches evaluates a Deployment LabelSelector against Pod labels.
func SelectorMatches(selector *metav1.LabelSelector, labels map[string]string) (bool, error) {
	if selector == nil {
		return false, nil
	}
	for k, v := range selector.MatchLabels {
		if labels[k] != v {
			return false, nil
		}
	}
	for _, term := range selector.MatchExpressions {
		val, exists := labels[term.Key]
		inValues := false
		for _, candidate := range term.Values {
			if candidate == val {
				inValues = true
				break
			}
		}
		var matched bool
		switch term.Operator {
		case metav1.LabelSelectorOpIn:
			matched = exists && inValues
		case metav1.LabelSelectorOpNotIn:
			matched = !exists || !inValues
		case metav1.LabelSelectorOpExists:
			matched = exists
		case metav1.LabelSelectorOpDoesNotExist:
			matched = !exists
		default:
			return false, fmt.Errorf("unknown label selector operator %q", term.Operator)
		}
		if !matched {
			return false, nil
		}
	}
	return true, nil
}
