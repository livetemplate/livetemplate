package send

import (
	"bytes"
	"io"
	"net/http/httptest"
	"testing"
)

func BenchmarkParseActionFromHTTP(b *testing.B) {
	jsonData := `{"action":"increment","data":{"value":5}}`

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		body := io.NopCloser(bytes.NewBufferString(jsonData))
		req := httptest.NewRequest("POST", "/action", body)
		req.Header.Set("Content-Type", "application/json")

		_, err := ParseActionFromHTTP(req)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseActionFromWebSocket(b *testing.B) {
	jsonData := []byte(`{"action":"increment","data":{"value":5}}`)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, err := ParseActionFromWebSocket(jsonData)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseActionScale(b *testing.B) {
	tests := []struct {
		name string
		data string
	}{
		{"small", `{"action":"click","data":{"id":1}}`},
		{"medium", `{"action":"update","data":{"id":1,"name":"test","email":"test@example.com","active":true}}`},
		{"large", `{"action":"update","data":{"id":1,"name":"test","email":"test@example.com","active":true,"field1":"value1","field2":"value2","field3":"value3","field4":"value4","field5":"value5"}}`},
	}

	for _, tt := range tests {
		b.Run(tt.name+"-http", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				body := io.NopCloser(bytes.NewBufferString(tt.data))
				req := httptest.NewRequest("POST", "/action", body)
				req.Header.Set("Content-Type", "application/json")

				_, err := ParseActionFromHTTP(req)
				if err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(tt.name+"-ws", func(b *testing.B) {
			jsonData := []byte(tt.data)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_, err := ParseActionFromWebSocket(jsonData)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
