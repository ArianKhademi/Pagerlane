// Package conventions holds the telemetry names defined in docs/conventions.md.
// Every other package refers to these constants instead of spelling names
// inline, so a name can only drift in one place.
package conventions

// OpenTelemetry resource attributes.
const (
	AttrServiceName           = "service.name"
	AttrServiceVersion        = "service.version"
	AttrDeploymentEnvironment = "deployment.environment"
	AttrK8sNamespace          = "k8s.namespace.name"
	AttrK8sPod                = "k8s.pod.name"
	AttrK8sContainer          = "k8s.container.name"
	AttrAppStage              = "app.stage"
)

// Prometheus label names. They map one to one from the attributes above.
const (
	LabelServiceName           = "service_name"
	LabelDeploymentEnvironment = "deployment_environment"
	LabelK8sNamespace          = "k8s_namespace"
	LabelK8sPod                = "k8s_pod"
	LabelAppStage              = "app_stage"
)

// JSON log field names.
const (
	LogTraceID      = "trace_id"
	LogSpanID       = "span_id"
	LogSeverityText = "severity_text"
	LogServiceName  = "service.name"
	LogBody         = "body"
)

// LabelForAttr returns the Prometheus label for a resource attribute, and
// false when the conventions define no label for it.
func LabelForAttr(attr string) (string, bool) {
	l, ok := map[string]string{
		AttrServiceName:           LabelServiceName,
		AttrDeploymentEnvironment: LabelDeploymentEnvironment,
		AttrK8sNamespace:          LabelK8sNamespace,
		AttrK8sPod:                LabelK8sPod,
		AttrAppStage:              LabelAppStage,
	}[attr]
	return l, ok
}
