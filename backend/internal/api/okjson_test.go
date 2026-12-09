package api

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestOkJSONRefusesUnencodableWithError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &Server{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	s.okJSON(c, map[string]float64{"v": math.NaN()})
	if w.Code != http.StatusInternalServerError || w.Body.Len() == 0 {
		t.Fatalf("code %d body %q", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	s.okJSON(c, map[string]float64{"v": 1})
	if w.Code != http.StatusOK || w.Body.String() != `{"v":1}` {
		t.Fatalf("code %d body %q", w.Code, w.Body.String())
	}
}
