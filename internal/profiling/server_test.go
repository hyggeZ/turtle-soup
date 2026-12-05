package profiling

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStartDisabledAndRejectsPublicAddresses(t *testing.T) {
	server, err := Start("PPROF_ADDR", " ")
	if server != nil || err != nil {
		t.Fatalf("关闭时得到 server=%v err=%v", server, err)
	}
	for _, addr := range []string{"0.0.0.0:6060", "[::]:6060", "localhost:6060", "192.0.2.1:6060", ":6060"} {
		if server, err := Start("PPROF_ADDR", addr); server != nil || err == nil {
			t.Errorf("%q 应被拒绝", addr)
		}
	}
}

func TestRoutesRestrictMethodsPathsAndSampleTime(t *testing.T) {
	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/debug/pprof/heap", http.StatusOK},
		{http.MethodGet, "/debug/pprof/goroutine?debug=1", http.StatusOK},
		{http.MethodGet, "/debug/pprof/profile?seconds=31", http.StatusBadRequest},
		{http.MethodGet, "/debug/pprof/trace?seconds=NaN", http.StatusBadRequest},
		{http.MethodGet, "/debug/pprof/trace?seconds=-1", http.StatusBadRequest},
		{http.MethodGet, "/debug/pprof/cmdline", http.StatusNotFound},
		{http.MethodPost, "/debug/pprof/profile", http.StatusMethodNotAllowed},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			routes().ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("HTTP %d，期望 %d", w.Code, tc.status)
			}
		})
	}
}

func TestLoopbackHeapProfile(t *testing.T) {
	server, err := Start("PPROF_ADDR", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	res, err := http.Get("http://" + server.Addr + "/debug/pprof/heap")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || len(body) < 2 || body[0] != 0x1f || body[1] != 0x8b {
		t.Fatalf("堆剖析结果无效，HTTP %d，长度 %d，错误 %v", res.StatusCode, len(body), err)
	}
}
