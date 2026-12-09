package incident

import (
	"testing"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func TestSplitThreshold(t *testing.T) {
	cpu := "label_replace(max by (container_name) (rate(container_cpu_usage_nanoseconds_total{container_name=\"ad\"}[1m])) / 1e9, \"service_name\", \"$1\", \"container_name\", \"(.*)\") > 0.5"
	sig, op, thr, ok := SplitThreshold(cpu)
	if !ok || op != ">" || thr != 0.5 || sig[len(sig)-1] != ')' {
		t.Fatalf("cpu: %q %q %v %v", sig, op, thr, ok)
	}
	// The error-ratio rule has a second comparison joined by "and": no chart.
	if _, _, _, ok := SplitThreshold("(a / b) > 0.05 and c > 0.02"); ok {
		t.Fatal("compound expression accepted")
	}
	if _, _, _, ok := SplitThreshold("up"); ok {
		t.Fatal("expression without threshold accepted")
	}
}

func TestExprFromGeneratorURL(t *testing.T) {
	u := "http://7f9a0e17c6f2:9090/graph?g0.expr=max+by+%28group%29+%28kafka_consumer_group_lag_sum_ratio%29+%3E+50&g0.tab=1"
	if got := ExprFromGeneratorURL(u); got != "max by (group) (kafka_consumer_group_lag_sum_ratio) > 50" {
		t.Fatalf("got %q", got)
	}
}

func TestMatchSeriesPicksAlertedGroup(t *testing.T) {
	series := []ds.Series{
		{Labels: map[string]string{"group": "accounting", "deployment_environment": "demo"}},
		{Labels: map[string]string{"group": "fraud-detection", "deployment_environment": "demo"}},
	}
	alert := map[string]string{"alertname": "KafkaConsumerLagHigh", "group": "fraud-detection", "service_name": "fraud-detection", "deployment_environment": "demo"}
	if got := MatchSeries(series, alert); got.Labels["group"] != "fraud-detection" {
		t.Fatalf("got %v", got.Labels)
	}
}
