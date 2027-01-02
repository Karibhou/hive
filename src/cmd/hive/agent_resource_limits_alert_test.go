package main

import "testing"

type fakeAgentLimitsSink struct{ alerts map[string]string }

func (f *fakeAgentLimitsSink) AddSystemAlert(id, severity, message string) {
	f.alerts[id] = severity + ": " + message
}
func (f *fakeAgentLimitsSink) ClearSystemAlert(id string) { delete(f.alerts, id) }

type fakeAgentLimitsSource string

func (f fakeAgentLimitsSource) ResourceLimitsAlert() string { return string(f) }

func TestReconcileAgentResourceLimitsAlert(t *testing.T) {
	sink := &fakeAgentLimitsSink{alerts: map[string]string{}}
	reconcileAgentResourceLimitsAlert(sink, fakeAgentLimitsSource("limits are off"))
	if got := sink.alerts[agentResourceLimitsAlertID]; got != "warning: limits are off" {
		t.Fatalf("alert = %q", got)
	}
	reconcileAgentResourceLimitsAlert(sink, fakeAgentLimitsSource(""))
	if len(sink.alerts) != 0 {
		t.Fatalf("alert not cleared once limits apply: %v", sink.alerts)
	}
	sink.alerts[agentResourceLimitsAlertID] = "stale"
	reconcileAgentResourceLimitsAlert(sink, struct{}{})
	if len(sink.alerts) != 0 {
		t.Fatalf("a runtime without limits kept the alert: %v", sink.alerts)
	}
	reconcileAgentResourceLimitsAlert(nil, fakeAgentLimitsSource("x"))
}
