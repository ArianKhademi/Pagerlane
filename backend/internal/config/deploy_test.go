package config

import (
	"net/http"
	"path/filepath"
	"testing"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/all"
)

// Every shipped config parses, routes each signal to an adapter that can
// serve it, and has query templates that render.
func TestDeployConfigsLoad(t *testing.T) {
	files, _ := filepath.Glob("../../../deploy/pagerlane*.yaml")
	if len(files) < 5 {
		t.Fatalf("found %d configs", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			c, err := Load(f)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ds.Build(c.DataSources, c.Routing, http.DefaultClient); err != nil {
				t.Fatal(err)
			}
			if c.Study.Enabled {
				ids := ""
				for _, s := range c.Study.Scenarios {
					ids += s.ID + " "
				}
				if ids != "S1 R2 R3 " {
					t.Errorf("study scenarios = %s; every config must carry the same task set", ids)
				}
			}
		})
	}
}
