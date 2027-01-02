package main

// agentResourceLimitsAlertID is the dashboard system-alert id for "agents run
// without their own memory and CPU limit because this host does not allow it"
// (hivecommons/hive#29626). Raised and cleared level-triggered, once per
// evaluation cycle.
const agentResourceLimitsAlertID = "agent-resource-limits-off"

// agentResourceLimitsSource is implemented by the agent manager.
type agentResourceLimitsSource interface {
	ResourceLimitsAlert() string
}

// agentResourceLimitsSink is the subset of *dashboard.Server used.
type agentResourceLimitsSink interface {
	AddSystemAlert(id, severity, message string)
	ClearSystemAlert(id string)
}

// reconcileAgentResourceLimitsAlert raises the banner while any agent's limit
// could not be applied and clears it otherwise. A runtime that does not apply
// limits (any other crux.Runtime) leaves it cleared.
func reconcileAgentResourceLimitsAlert(sink agentResourceLimitsSink, rt any) {
	if sink == nil {
		return
	}
	if src, ok := rt.(agentResourceLimitsSource); ok {
		if msg := src.ResourceLimitsAlert(); msg != "" {
			sink.AddSystemAlert(agentResourceLimitsAlertID, "warning", msg)
			return
		}
	}
	sink.ClearSystemAlert(agentResourceLimitsAlertID)
}
