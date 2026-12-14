package prom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.URL.Query().Get("query") == "" {
			t.Errorf("query parameter missing")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
}

func TestVectorSample(t *testing.T) {
	srv := server(t, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"job":"api"},"value":[1700000000,"0.75"]}]}}`, 200)
	defer srv.Close()

	s, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "sum(rate(x[5m]))"})
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if s.Value != 0.75 || s.Raw != "0.75" {
		t.Fatalf("got %+v, want 0.75", s)
	}
	if s.Series != 1 {
		t.Fatalf("series = %d, want 1", s.Series)
	}
}

func TestScalarAndFullEndpoint(t *testing.T) {
	srv := server(t, `{"status":"success","data":{"resultType":"scalar","result":[1700000000,"42"]}}`, 200)
	defer srv.Close()

	s, err := Eval(context.Background(), Query{URL: srv.URL + "/api/v1/query", Expr: "scalar(up)"})
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if s.Value != 42 {
		t.Fatalf("value = %v, want 42", s.Value)
	}
}

func TestNoSeries(t *testing.T) {
	srv := server(t, `{"status":"success","data":{"resultType":"vector","result":[]}}`, 200)
	defer srv.Close()

	if _, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "up"}); err == nil {
		t.Fatal("expected an error for an empty vector")
	}
}

func TestQueryRejected(t *testing.T) {
	srv := server(t, `{"status":"error","errorType":"bad_data","error":"parse error at 1:1"}`, 400)
	defer srv.Close()

	_, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "up{"})
	if err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Fatalf("got %v, want the Prometheus error text", err)
	}
}

func TestNaNIsNotGradeable(t *testing.T) {
	srv := server(t, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1700000000,"NaN"]}]}}`, 200)
	defer srv.Close()

	if _, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "up"}); err == nil {
		t.Fatal("NaN must not become a gradeable number")
	}
}

func TestMatrixIsRefused(t *testing.T) {
	srv := server(t, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1,"1"],[2,"2"]]}]}}`, 200)
	defer srv.Close()

	_, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "rate(x[5m])"})
	if err == nil || !strings.Contains(err.Error(), "aggregate") {
		t.Fatalf("got %v, want guidance to aggregate", err)
	}
}

func TestEndpointURL(t *testing.T) {
	cases := map[string]string{
		"http://prom:9090":              "http://prom:9090/api/v1/query",
		"http://prom:9090/":             "http://prom:9090/api/v1/query",
		"http://prom:9090/api/v1":       "http://prom:9090/api/v1/query",
		"http://prom:9090/api/v1/query": "http://prom:9090/api/v1/query",
		"https://prom.example/thanos":   "https://prom.example/thanos/api/v1/query",
	}
	for in, want := range cases {
		got, err := endpointURL(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
	if _, err := endpointURL("prom:9090"); err == nil {
		t.Error("a URL without a scheme must be refused")
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"1"]}]}}`)
	}))
	defer srv.Close()

	_, err := Eval(context.Background(), Query{URL: srv.URL, Expr: "up", Timeout: 50 * time.Millisecond})
	if err == nil {
		t.Fatal("expected the timeout to fire")
	}
}
