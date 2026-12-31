package assessment

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseListing_KeepsTheDefinitionAsListed(t *testing.T) {
	parsed := parseTools(t, shareFileTool, `{"name":"plain"}`)
	require.Len(t, parsed.definitions, 2)
	assert.True(t, parsed.complete)

	share := parsed.definitions[0]
	assert.Equal(t, "drive.share_file", share.name)
	require.NotNil(t, share.description)
	assert.Contains(t, *share.description, "Share a file")
	var listed map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(shareFileTool), &listed))
	assert.JSONEq(t, string(listed["inputSchema"]), string(share.inputSchema))
	assert.JSONEq(t, string(listed["annotations"]), string(share.annotations))

	assert.Equal(t, toolDefinition{name: "plain"}, parsed.definitions[1])
}

func TestParseListing_Framing(t *testing.T) {
	body := string(listingBody(tool("a", "A")))
	tests := map[string]struct {
		contentType, body string
		requestID         any
		usable            bool
	}{
		"json":                         {"application/json; charset=utf-8", body, json.Number("7"), true},
		"one event":                    {"text/event-stream", "event: message\ndata: " + body + "\n\n", json.Number("7"), true},
		"CRLF":                         {"text/event-stream; charset=utf-8", "event: message\r\ndata: " + body + "\r\n\r\n", json.Number("7"), true},
		"CR":                           {"text/event-stream", "event: message\rdata: " + body + "\r\r", json.Number("7"), true},
		"UTF-8 BOM":                    {"text/event-stream", "\xef\xbb\xbfdata: " + body + "\n\n", json.Number("7"), true},
		"UTF-8 BOM before event line":  {"text/event-stream", "\xef\xbb\xbf\r\nevent: message\r\ndata: " + body + "\r\n\r\n", json.Number("7"), true},
		"two UTF-8 BOMs":               {"text/event-stream", "\xef\xbb\xbf\xef\xbb\xbfdata: " + body + "\n\n", json.Number("7"), false},
		"CRLF and no final blank line": {"text/event-stream", "event: message\r\ndata: " + body + "\r\n", json.Number("7"), false},
		"event without a line ending":  {"text/event-stream", "data: " + body, json.Number("7"), false},
		"event without a blank line":   {"text/event-stream", "data: " + body + "\n", json.Number("7"), false},
		"other events first": {"text/event-stream",
			": comment\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\nid: 1\ndata: {\"jsonrpc\":\"2.0\",\"id\":6,\"result\":{\"tools\":[]}}\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"ping\"}\n\ndata: not json\n\ndata:" + body + "\n\n",
			json.Number("7"), true},
		"server request and then an error": {"text/event-stream",
			"data: {\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"ping\"}\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\"error\":{\"code\":-32603,\"message\":\"failed\"}}\n\ndata: " + body + "\n\n",
			json.Number("7"), false},
		"request with a result": {"application/json", strings.Replace(body, `"result":`, `"method":"ping","result":`, 1), json.Number("7"), false},
		"string identifier":     {"application/json", strings.Replace(body, `"id":7`, `"id":"seven"`, 1), "seven", true},
		"different identifier":  {"text/event-stream", "data: " + body + "\n\n", json.Number("8"), false},
		"different type of id":  {"application/json", body, "7", false},
		"missing identifier":    {"application/json", strings.Replace(body, `"id":7,`, "", 1), json.Number("7"), false},
		"unknown content type":  {"text/html", body, json.Number("7"), false},
		"no content type":       {"", body, json.Number("7"), false},
		"error result":          {"application/json", `{"jsonrpc":"2.0","id":7,"error":{"code":-32603,"message":"failed"}}`, json.Number("7"), false},
		"error with a result":   {"application/json", strings.Replace(body, `"result":`, `"error":{"code":-32603,"message":"failed"},"result":`, 1), json.Number("7"), false},
		"null error":            {"application/json", strings.Replace(body, `"result":`, `"error":null,"result":`, 1), json.Number("7"), false},
		"no protocol version":   {"application/json", strings.Replace(body, `"jsonrpc":"2.0",`, "", 1), json.Number("7"), false},
		"other version":         {"application/json", strings.Replace(body, `"2.0"`, `"1.0"`, 1), json.Number("7"), false},
		"version is a number":   {"application/json", strings.Replace(body, `"2.0"`, `2.0`, 1), json.Number("7"), false},
		"two results":           {"application/json", strings.Replace(body, `"result":`, `"result":{"tools":[]},"result":`, 1), json.Number("7"), false},
		"tool with two names":   {"application/json", string(listingBody(`{"name":"b","name":"a"}`)), json.Number("7"), false},
		"invalid body":          {"application/json", body[:len(body)-1], json.Number("7"), false},
		"trailing data":         {"application/json", body + "{}", json.Number("7"), false},
		"empty body":            {"application/json", "", json.Number("7"), false},
		"no tools member":       {"application/json", `{"jsonrpc":"2.0","id":7,"result":{}}`, json.Number("7"), false},
		"tools is not a list":   {"application/json", `{"jsonrpc":"2.0","id":7,"result":{"tools":{}}}`, json.Number("7"), false},
		"tool is not an object": {"application/json", `{"jsonrpc":"2.0","id":7,"result":{"tools":["a"]}}`, json.Number("7"), false},
		"unknown fields":        {"application/json", `{"jsonrpc":"2.0","id":7,"x":1,"result":{"_meta":{"a":1},"ttlMs":5,"tools":[{"name":"a","description":"A","title":"T","execution":{}}]}}`, json.Number("7"), true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			parsed, err := parseListing(tt.contentType, []byte(tt.body), tt.requestID, false)
			if !tt.usable {
				require.Error(t, err)
				assert.Empty(t, parsed.definitions)
				return
			}
			require.NoError(t, err)
			require.Len(t, parsed.definitions, 1)
			assert.Equal(t, "a", parsed.definitions[0].name)
		})
	}
}

func TestParseListing_Pages(t *testing.T) {
	page := func(cursor string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":7,"result":{"nextCursor":` + cursor + `,"tools":[{"name":"a"}]}}`)
	}
	tests := map[string]struct {
		cursor       string
		requestPaged bool
		complete     bool
	}{
		"next cursor":       {`"next"`, false, false},
		"empty next cursor": {`""`, false, false},
		"null next cursor":  {`null`, false, true},
		"last page":         {`null`, true, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			parsed, err := parseListing("application/json", page(tt.cursor), json.Number("7"), tt.requestPaged)
			require.NoError(t, err)
			assert.Equal(t, tt.complete, parsed.complete)
		})
	}
	_, err := parseListing("application/json", page(`5`), json.Number("7"), false)
	assert.Error(t, err)
}

func TestParseListing_OmitsToolsItCannotUse(t *testing.T) {
	long := strings.Repeat("ü", 255)
	parsed := parseTools(t,
		`{"name":"valid"}`,
		tool(long, "255 characters"),
		tool(long+"a", "256 characters"),
		`{"name":""}`,
		`{"description":"no name"}`,
		`{"name":5}`,
		`{"name":"bad_description","description":5}`,
		`{"name":"bad_schema","inputSchema":[]}`,
		`{"name":"bad_annotations","annotations":"x"}`,
		`{"name":"twice","description":"first"}`,
		`{"name":"twice","description":"second"}`,
		`{"name":"case","description":"used","Description":"not a member"}`,
	)
	names := map[string]string{}
	for _, definition := range parsed.definitions {
		description := ""
		if definition.description != nil {
			description = *definition.description
		}
		names[definition.name] = description
	}
	assert.Equal(t, map[string]string{"valid": "", long: "255 characters", "case": "used"}, names)
}

func TestListingRecorder_Limits(t *testing.T) {
	body := listingBody(tool("a", "A"))
	record := func(limit int, chunks ...[]byte) (*Store, ListingResult) {
		store := NewStore()
		recorder := newListingRecorder(store, ListingRequest{Partition: testPartition("alice@example.com"), TargetServer: "drive", RequestID: json.Number("7")}, limit)
		recorder.Headers("200", "application/json", "")
		for _, chunk := range chunks {
			recorder.Write(chunk)
		}
		return store, recorder.finish(true)
	}
	store, result := record(len(body), body[:10], body[10:], nil)
	assert.Equal(t, ListingStored, result)
	assert.Equal(t, 1, store.Len())

	store, result = record(len(body)-1, body[:10], body[10:], nil)
	assert.Equal(t, ListingTooLarge, result)
	assert.Zero(t, store.Len())
}

func TestListingRecorder_UnusableResponses(t *testing.T) {
	partition := testPartition("alice@example.com")
	tests := map[string]struct {
		status, encoding string
		complete         bool
	}{
		"error status":     {"500", "", true},
		"accepted":         {"202", "", true},
		"no status":        {"", "", true},
		"content encoding": {"200", "gzip", true},
		"interrupted":      {"200", "", false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store := NewStore()
			store.apply(partition, "drive", parseTools(t, `{"name":"old"}`))
			recorder := newListingRecorder(store, ListingRequest{Partition: partition, TargetServer: "drive", RequestID: json.Number("7")}, 1<<20)
			recorder.Headers(tt.status, "application/json", tt.encoding)
			recorder.Write(listingBody(`{"name":"new"}`))
			assert.Equal(t, ListingNotParsed, recorder.finish(tt.complete))
			assert.Zero(t, store.Len())
		})
	}
}

func TestListingRecorder_EventStreamReady(t *testing.T) {
	body := string(listingBody(tool("a", "A")))
	partition := testPartition("alice@example.com")

	t.Run("split BOM and CRLF across chunks", func(t *testing.T) {
		store := NewStore()
		recorder := newListingRecorder(store, ListingRequest{Partition: partition, TargetServer: "drive", RequestID: json.Number("7")}, 1<<20)
		recorder.Headers("200", "text/event-stream; charset=utf-8", "")

		for _, chunk := range []string{
			"\xef\xbb",
			"\xbfdata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\r\n\r",
			"\ndata: " + body[:15],
			body[15:] + "\r",
		} {
			recorder.Write([]byte(chunk))
			assert.False(t, recorder.Ready())
		}
		recorder.Write([]byte("\n\r\n"))
		assert.True(t, recorder.Ready())
		assert.Equal(t, ListingStored, recorder.finish(true))
		assert.Equal(t, 1, store.Len())
	})

	t.Run("json waits for end of stream", func(t *testing.T) {
		store := NewStore()
		recorder := newListingRecorder(store, ListingRequest{Partition: partition, TargetServer: "drive", RequestID: json.Number("7")}, 1<<20)
		recorder.Headers("200", "application/json", "")
		recorder.Write([]byte(body + "\n\n"))
		assert.False(t, recorder.Ready())
	})
}

func TestListingRecorder_EventStreamChunks(t *testing.T) {
	body := string(listingBody(tool("a", "A")))
	split := strings.Index(body, ",") + 1
	partition := testPartition("alice@example.com")
	for name, format := range map[string]string{
		"LF":   "\n",
		"CRLF": "\r\n",
		"CR":   "\r",
	} {
		t.Run(name, func(t *testing.T) {
			stream := "\xef\xbb\xbf" + strings.ReplaceAll(": keepalive\n\n"+
				"data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"+
				"event: message\ndata: "+body[:split]+"\ndata: "+body[split:]+"\n\n", "\n", format)
			for size := 1; size <= len(stream); size++ {
				store := NewStore()
				recorder := newListingRecorder(store, ListingRequest{Partition: partition, TargetServer: "drive", RequestID: json.Number("7")}, 1<<20)
				recorder.Headers("200", "text/event-stream", "")
				for chunk := range slices.Chunk([]byte(stream), size) {
					recorder.Write(chunk)
				}
				require.True(t, recorder.Ready(), "chunk size %d", size)
				require.Equal(t, ListingStored, recorder.finish(true), "chunk size %d", size)
				require.Equal(t, 1, store.Len(), "chunk size %d", size)
			}
		})
	}
}

// A scan that starts again for each chunk needs many seconds for these streams.
func TestListingRecorder_ScansALongEventStreamOnce(t *testing.T) {
	const limit = 1 << 20
	for name, line := range map[string]string{
		"one event with many lines": "data: " + strings.Repeat("x", 57) + "\n",
		"many events without data":  ": " + strings.Repeat("x", 60) + "\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			recorder := newListingRecorder(NewStore(), ListingRequest{Partition: testPartition("alice@example.com"), TargetServer: "drive", RequestID: json.Number("7")}, limit)
			recorder.Headers("200", "text/event-stream", "")
			started := time.Now()
			for range limit / len(line) {
				recorder.Write([]byte(line))
			}
			assert.Less(t, time.Since(started), 5*time.Second)
			assert.False(t, recorder.Ready())
			assert.Greater(t, len(recorder.body), limit-len(line))
		})
	}
}

func TestListingRecorder_InvalidProtocolMessages(t *testing.T) {
	partition := testPartition("alice@example.com")
	for name, body := range map[string]string{
		"invalid version":     `{"jsonrpc":"1.0","id":7,"result":{"tools":[{"name":"new"}]}}`,
		"error with a result": `{"jsonrpc":"2.0","id":7,"error":{"code":-32603,"message":"failed"},"result":{"tools":[{"name":"new"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			store := NewStore()
			store.apply(partition, "drive", parseTools(t, `{"name":"old"}`))
			recorder := newListingRecorder(store, ListingRequest{Partition: partition, TargetServer: "drive", RequestID: json.Number("7"), Paged: true}, 1<<20)
			recorder.Headers("200", "application/json", "")
			recorder.Write([]byte(body))
			assert.Equal(t, ListingNotParsed, recorder.finish(true))
			for _, tool := range []string{"old", "new"} {
				_, status := store.lookup(partition, "drive", tool)
				assert.Equal(t, StatusDefinitionMissing, status)
			}
		})
	}
}

func FuzzParseListing(f *testing.F) {
	f.Add("application/json", listingBody(shareFileTool), false)
	f.Add("text/event-stream", append([]byte("event: message\ndata: "), append(listingBody(shareFileTool), '\n', '\n')...), true)
	f.Add("text/event-stream", []byte("data:\n\ndata: [\ndata: ]\n\n"), false)
	f.Add("application/json", []byte(`{"jsonrpc":"2.0","id":7,"result":{"tools":[null]}}`), false)
	f.Fuzz(func(t *testing.T, contentType string, body []byte, paged bool) {
		parsed, err := parseListing(contentType, body, json.Number("7"), paged)
		if err != nil && len(parsed.definitions) != 0 {
			t.Fatal("an unusable listing has definitions")
		}
		if paged && parsed.complete {
			t.Fatal("a page is a complete listing")
		}
		for _, definition := range parsed.definitions {
			if definition.name == "" {
				t.Fatal("a definition has no name")
			}
			if _, err := definition.canonical(); err != nil {
				t.Fatalf("a parsed definition has no canonical form: %v", err)
			}
		}
	})
}
