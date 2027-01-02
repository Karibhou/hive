package agentlimitsalert

import "testing"

type fakeSink struct{ alerts map[string]string }

func (f *fakeSink) AddSystemAlert(id, severity, message string) {
	f.alerts[id] = severity + ": " + message
}
func (f *fakeSink) ClearSystemAlert(id string) { delete(f.alerts, id) }

type fakeSource string

func (f fakeSource) ResourceLimitsAlert() string { return string(f) }

func TestReconcile(t *testing.T) {
	sink := &fakeSink{alerts: map[string]string{}}
	Reconcile(sink, fakeSource("limits are off"))
	if got := sink.alerts[alertID]; got != "warning: limits are off" {
		t.Fatalf("alert = %q", got)
	}
	Reconcile(sink, fakeSource(""))
	if len(sink.alerts) != 0 {
		t.Fatalf("alert not cleared once limits apply: %v", sink.alerts)
	}
	sink.alerts[alertID] = "stale"
	Reconcile(sink, struct{}{})
	if len(sink.alerts) != 0 {
		t.Fatalf("a runtime without limits kept the alert: %v", sink.alerts)
	}
	Reconcile(nil, fakeSource("x"))
}
