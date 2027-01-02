// Package agentlimitsalert keeps the dashboard alert for agents that run
// without their own memory and CPU limit in step with the agent runtime.
package agentlimitsalert

// alertID is the dashboard system-alert id for "agents run
// without their own memory and CPU limit because this host does not allow it"
// (hivecommons/hive#29626). Raised and cleared level-triggered, once per
// evaluation cycle.
const alertID = "agent-resource-limits-off"

// source is implemented by the agent manager.
type source interface {
	ResourceLimitsAlert() string
}

// Sink is the subset of *dashboard.Server used.
type Sink interface {
	AddSystemAlert(id, severity, message string)
	ClearSystemAlert(id string)
}

// Reconcile raises the banner while any agent's limit
// could not be applied and clears it otherwise. A runtime that does not apply
// limits (any other crux.Runtime) leaves it cleared.
func Reconcile(sink Sink, rt any) {
	if sink == nil {
		return
	}
	if src, ok := rt.(source); ok {
		if msg := src.ResourceLimitsAlert(); msg != "" {
			sink.AddSystemAlert(alertID, "warning", msg)
			return
		}
	}
	sink.ClearSystemAlert(alertID)
}
