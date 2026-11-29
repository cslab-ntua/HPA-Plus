package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/cslab-ntua/HPA-Plus/api/v1alpha1"
	"github.com/cslab-ntua/HPA-Plus/internal/cgroup"
	requestforecast "github.com/cslab-ntua/HPA-Plus/internal/prediction/requestdemand"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// cpuOnlyGatherer completes every cgroup window, so a cpuOnly model stores a new slot.
type cpuOnlyGatherer struct{ demandIntegrationGatherer }

func (*cpuOnlyGatherer) GatherCgroupResources(_ context.Context, _ string, _ labels.Selector, from, to time.Time) (*cgroup.WorkloadObservation, error) {
	return &cgroup.WorkloadObservation{From: from, To: to, SourceAt: to, CPUSeconds: 60, Complete: true, InventoryComplete: true}, nil
}

func TestCPUOnlyForecastsMeasuredCPUWithoutTraffic(t *testing.T) {
	r, owner, scale, now := demandIntegrationFixture(t)
	ctx := context.Background()
	model := &owner.Spec.Models[0]
	model.RequestDemand, model.CPUOnly = nil, true
	tolerance := .1
	model.PredictivePolicy = &api.PredictivePolicy{ScaleUpLeadSeconds: 30, Tolerance: &tolerance}
	object := &appsv1.Deployment{}
	if err := r.Client.Get(ctx, client.ObjectKey{Namespace: "a", Name: "app"}, object); err != nil {
		t.Fatal(err)
	}
	raw, _ := runtime.DefaultUnstructuredConverter.ToUnstructured(object)
	template := raw["spec"].(map[string]interface{})["template"]
	// The Prometheus address is not part of a cpuOnly model's identity.
	identity := demandHash([]interface{}{string(owner.UID), scaleTargetIdentity(owner, scale), model, template, demandMeasurementSource, ""})
	cm, state, err := r.loadDemandState(ctx, owner, model, identity)
	if err != nil {
		t.Fatal(err)
	}
	state.CreatedAt = now.Add(-time.Hour)
	state.LastSlot = now.Add(-4 * time.Second)
	state.LastFitSlot = state.LastSlot.Add(-30 * time.Second)
	var sampled []api.TimestampedSample
	for i := 0; i < 62; i++ {
		until := state.LastSlot.Add(time.Duration(i-61) * 30 * time.Second)
		millicores := int64(300)
		if i >= 59 {
			millicores = 2000
		}
		state.Observations = append(state.Observations, demandRow(until, map[string]float64{}))
		sampled = append(sampled, cpuSample(until.Add(-time.Second), millicores, 3))
	}
	if err := r.saveDemandState(ctx, cm, state); err != nil {
		t.Fatal(err)
	}
	r.WorkloadRunner = demandIntegrationRunner(func(string, string, int) (string, error) {
		t.Fatal("cpuOnly must not call the worker directly")
		return "", nil
	})
	fake := &reconstructedRuntime{cpu: 1200}
	r.Runtime = fake
	request, target := int64(1000), int32(60)
	snapshot := cpuMetricSnapshot{RequestPerPodMillicores: &request, TargetUtilizationPercentage: &target, TargetIdentity: scaleTargetIdentity(owner, scale)}

	// No traffic Prometheus is configured at all.
	report := &api.ModelStatus{}
	n, _, usable := r.processRequestDemand(ctx, owner, model, scale, snapshot, report, sampled)
	if !usable || n != 4 {
		t.Fatalf("measured demand must floor a low forecast: n=%d usable=%v status=%+v", n, usable, report.RequestDemand)
	}
	d := report.RequestDemand
	if d.Source != "request-demand" || d.State != "qualified" || d.Target != api.RequestDemandTargetMeasuredCPU || d.DecidedBy != "floor" ||
		d.ForecastOnlyReplicas != 2 || d.FloorReplicas != 4 || d.MeasuredCores != 2 || d.ReconstructedCores != 2 ||
		d.ReconstructionFallbacks != 0 || report.HistorySamples != 60 {
		t.Fatalf("cpuOnly status: %+v samples=%d", d, report.HistorySamples)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("CPU forecaster not run exactly once: %d", len(fake.requests))
	}
	history := fake.requests[0].History
	if len(history) != 60 || *history[59].TotalCPUUsageMillicores != 2000 || *history[0].TotalCPUUsageMillicores != 300 {
		t.Fatalf("the forecaster must get measured CPU: %d samples, newest %d", len(history), *history[59].TotalCPUUsageMillicores)
	}

	// A Prometheus set for other models is never queried, the history survives it, and a new slot is stored
	// without traffic while the stored rows stay one history long.
	var queried atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		queried.Add(1)
		http.Error(w, "cpuOnly must not read traffic", http.StatusInternalServerError)
	}))
	defer server.Close()
	r.TrafficPrometheusURL = server.URL
	r.Gatherer = &cpuOnlyGatherer{demandIntegrationGatherer{source: "metrics-server-v1"}}
	*now = now.Add(30 * time.Second)
	report = &api.ModelStatus{}
	if _, _, usable := r.processRequestDemand(ctx, owner, model, scale, snapshot, report, sampled); !usable {
		t.Fatalf("cpuOnly history lost after the Prometheus address changed: %+v", report.RequestDemand)
	}
	if queried.Load() != 0 {
		t.Fatalf("cpuOnly queried Prometheus %d times", queried.Load())
	}
	updated := &corev1.ConfigMap{}
	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(cm), updated); err != nil {
		t.Fatal(err)
	}
	var saved demandState
	if err := json.Unmarshal([]byte(updated.Data["state"]), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.LastSlot.After(state.LastSlot) || len(saved.Observations) != 60 || len(saved.ForecastEvents) != 1 {
		t.Fatalf("new slot not stored as one history: lastSlot=%v rows=%d events=%d", saved.LastSlot, len(saved.Observations), len(saved.ForecastEvents))
	}
	newest := saved.Observations[len(saved.Observations)-1]
	if newest.ArrivalsPerSecond != nil || newest.Features["cpu_usage"].Value == nil || *newest.Features["cpu_usage"].Value != 2 {
		t.Fatalf("new cpuOnly row must hold measured CPU and no traffic: %+v", newest)
	}
}

func TestRetainKeepsOneHistoryOfCPUOnlyRows(t *testing.T) {
	start := time.Date(2026, 10, 20, 17, 0, 0, 0, time.UTC)
	var rows []requestforecast.Observation
	for i := 0; i < 100; i++ {
		rows = append(rows, demandRow(start.Add(time.Duration(i)*30*time.Second), map[string]float64{"cpu_usage": 1}))
	}
	if kept := retainDemandObservations(rows, 60, true); len(kept) != 60 || !kept[59].Until.Equal(rows[99].Until) {
		t.Fatalf("cpuOnly keeps %d rows, want the newest 60", len(kept))
	}
	// Request demand counts only rows with arrivals, so the same rows are all kept up to four histories.
	if kept := retainDemandObservations(rows, 60, false); len(kept) != 100 {
		t.Fatalf("request demand without arrivals kept %d rows, want all 100", len(kept))
	}
}

func TestCPUOnlyTakesTheDemandPath(t *testing.T) {
	period := 30000
	instance := &api.HPAPlus{Spec: api.HPAPlusSpec{SyncPeriod: &period, Models: []api.Model{{CPUOnly: true}}}}
	if !hasRequestDemand(instance) || !reconstructsCPU(&instance.Spec.Models[0]) {
		t.Fatal("a cpuOnly model must take the demand path")
	}
	now := time.Date(2026, 10, 20, 17, 0, 10, 0, time.UTC)
	if got := requestDemandRequeue(instance, now, time.Minute, time.Time{}); got > reconstructedFastWindow(30*time.Second) {
		t.Fatalf("cpuOnly must decide at least once per fast window, requeue %v", got)
	}
	plain := &api.HPAPlus{Spec: api.HPAPlusSpec{SyncPeriod: &period, Models: []api.Model{{}}}}
	if hasRequestDemand(plain) {
		t.Fatal("a model with neither setting must not take the demand path")
	}
}
