package flags

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Shape copied from the OpenTelemetry Demo 3.1.0 flagd-ui API tests
// (src/flagd-ui/test/flagd_ui_web/controllers/feature_controller_test.exs).
const doc = `{"flags":{
 "paymentFailure":{"state":"ENABLED","defaultVariant":"off","description":"Fail payment service charge requests n%",
   "variants":{"10%":0.1,"100%":1,"25%":0.25,"50%":0.5,"75%":0.75,"90%":0.95,"off":0}},
 "adHighCpu":{"state":"ENABLED","defaultVariant":"off","description":"Triggers high cpu load in the ad service",
   "variants":{"off":false,"on":true}}}}`

func TestListAndSet(t *testing.T) {
	var written map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feature/api/read":
			_, _ = w.Write([]byte(doc))
		case "/feature/api/write":
			if err := json.NewDecoder(r.Body).Decode(&written); err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte("{}"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &FlagdUI{URL: srv.URL + "/feature/", Client: srv.Client()}
	ctx := context.Background()

	fs, err := f.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 || fs[0].Key != "adHighCpu" || fs[1].DefaultVariant != "off" || len(fs[1].Variants) != 7 {
		t.Fatalf("List = %+v", fs)
	}

	if err := f.SetDefaultVariant(ctx, "paymentFailure", "50%"); err != nil {
		t.Fatal(err)
	}
	flags := written["data"].(map[string]any)["flags"].(map[string]any)
	if got := flags["paymentFailure"].(map[string]any)["defaultVariant"]; got != "50%" {
		t.Fatalf("written defaultVariant = %v", got)
	}
	if _, ok := flags["adHighCpu"]; !ok {
		t.Fatal("write dropped the other flags; flagd-ui replaces the whole document")
	}

	if err := f.SetDefaultVariant(ctx, "paymentFailure", "33%"); err == nil {
		t.Fatal("unknown variant accepted")
	}
	if err := f.SetDefaultVariant(ctx, "nope", "on"); err == nil {
		t.Fatal("unknown flag accepted")
	}
}
