package modelserving

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/prometheus"
)

type usageSeriesResponse struct {
	Configured bool          `json:"configured"`
	Series     []usageSeries `json:"series"`
	Input      [][2]float64  `json:"input"`
	Output     [][2]float64  `json:"output"`
}

// usagePrometheus answers range queries of the input and output token
// counters with the given streams, and fails every query when both are nil.
func usagePrometheus(t *testing.T, input, output []map[string]any) *prometheus.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if input == nil && output == nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"status":"error","errorType":"execution","error":"query timed out"}`))
			return
		}
		result := input
		if strings.Contains(r.FormValue("query"), outputTokenMetric) {
			result = output
		}
		if result == nil {
			result = []map[string]any{}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"resultType": "matrix", "result": result},
		}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	client, err := prometheus.NewClientWithRoundTripper(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func usageStream(caller string, values ...any) map[string]any {
	return map[string]any{"metric": map[string]string{callerLabel: caller}, "values": values}
}

func getUsageSeries(t *testing.T, client *prometheus.Client) (int, usageSeriesResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Params = gin.Params{{Key: "cluster", Value: "test"}}
	c.Request = httptest.NewRequest(http.MethodGet, "/?start=600&end=1200&step=600", nil)
	(&Handler{cm: testClusters{"test": &cluster.ClientSet{PromClient: client}}}).GetUsageSeries(c)
	var response usageSeriesResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return recorder.Code, response
}

func TestGetUsageSeries(t *testing.T) {
	input := []map[string]any{
		usageStream("app", []any{600, "10"}, []any{1200, "20"}),
		usageStream("rag", []any{1200, "5"}),
	}
	tests := []struct {
		name          string
		input, output []map[string]any
		want          usageSeriesResponse
	}{
		{
			name:   "adds up the callers for input and output",
			input:  input,
			output: []map[string]any{usageStream("app", []any{600, "1"}, []any{1200, "2"})},
			want: usageSeriesResponse{
				Configured: true,
				Series: []usageSeries{
					{Caller: "app", Points: [][2]float64{{600, 11}, {1200, 22}}},
					{Caller: "rag", Points: [][2]float64{{1200, 5}}},
				},
				Input:  [][2]float64{{600, 10}, {1200, 25}},
				Output: [][2]float64{{600, 1}, {1200, 2}},
			},
		},
		{
			name:  "has no output points when only embeddings were requested",
			input: input,
			want: usageSeriesResponse{
				Configured: true,
				Series: []usageSeries{
					{Caller: "app", Points: [][2]float64{{600, 10}, {1200, 20}}},
					{Caller: "rag", Points: [][2]float64{{1200, 5}}},
				},
				Input:  [][2]float64{{600, 10}, {1200, 25}},
				Output: [][2]float64{},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, got := getUsageSeries(t, usagePrometheus(t, tt.input, tt.output))
			if code != http.StatusOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %d %+v, want %+v", code, got, tt.want)
			}
		})
	}
}

func TestGetUsageSeriesWithoutPrometheus(t *testing.T) {
	code, got := getUsageSeries(t, nil)
	want := usageSeriesResponse{Series: []usageSeries{}, Input: [][2]float64{}, Output: [][2]float64{}}
	if code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("got %d %+v, want %+v", code, got, want)
	}
}

func TestGetUsageSeriesReportsFailedQuery(t *testing.T) {
	if code, _ := getUsageSeries(t, usagePrometheus(t, nil, nil)); code != http.StatusBadGateway {
		t.Errorf("got status %d, want %d", code, http.StatusBadGateway)
	}
}
