package custombody

import (
	"encoding/json"
	"strings"
	"testing"
)

// BenchmarkResponsesUnmarshalManyEmptyParts measures the memory decoded from a
// sub-4 MiB body packed with many empty content parts. Empty parts carry no
// text or media, so they must not materialize in ResponsesOutputItem.Content.
func BenchmarkResponsesUnmarshalManyEmptyParts(b *testing.B) {
	const parts = 100000
	var sb strings.Builder
	sb.WriteString(`{"status":"completed","output":[{"type":"message","content":[`)
	for i := 0; i < parts; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{}`)
	}
	sb.WriteString(`]}]}`)
	data := []byte(sb.String())
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	contentParts := 0
	for i := 0; i < b.N; i++ {
		var resp ResponsesResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			b.Fatal(err)
		}
		contentParts = len(resp.Output[0].Content)
	}
	b.ReportMetric(float64(contentParts), "content-parts")
}
