package assessment

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"mime"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxToolNameLength = 255
	statusOK          = "200"
	contentTypeJSON   = "application/json"
	contentTypeEvents = "text/event-stream"
	jsonRPCVersion    = "2.0"
)

var errUnusableListing = errors.New("tools/list response is not usable")

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// toolDefinition is a tool as its server listed it. The server controls each field.
type toolDefinition struct {
	name        string
	description *string
	inputSchema json.RawMessage
	annotations json.RawMessage
}

type toolDocument struct {
	Name        string          `json:"name"`
	Description *string         `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
}

func (d toolDefinition) document() toolDocument {
	return toolDocument{Name: d.name, Description: d.description, InputSchema: d.inputSchema, Annotations: d.annotations}
}

func (d toolDefinition) canonical() ([]byte, error) {
	return canonicalJSON(d.document())
}

type listing struct {
	definitions []toolDefinition
	// rejected has the names of listed tools without a usable definition.
	rejected []string
	// complete is false for a page. A page does not show which other tools the server has.
	complete bool
}

// parseListing reads the JSON-RPC response with requestID from a tools/list response body.
func parseListing(contentType string, body []byte, requestID any, paged bool) (listing, error) {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return listing{}, errUnusableListing
	}
	switch mediaType {
	case contentTypeJSON:
		return parseListingMessage(body, requestID, paged)
	case contentTypeEvents:
		for _, data := range eventData(body) {
			if isResponse(data, requestID) {
				return parseListingMessage(data, requestID, paged)
			}
		}
	}
	return listing{}, errUnusableListing
}

// eventData returns the data of each event of a server-sent event stream. A blank line ends an
// event, thus an event that the end of the stream cuts off is not an event.
func eventData(stream []byte) [][]byte {
	var events [][]byte
	var scanner eventScanner
	for {
		data, ok := scanner.next(stream)
		if !ok {
			return events
		}
		events = append(events, data)
	}
}

// eventScanner reads the events of a stream that can grow between two calls. It keeps its position
// in an incomplete event, thus it reads each complete line only one time.
type eventScanner struct {
	offset  int
	data    []byte
	started bool
	// afterCR is true if a CR ended the last line. An LF that follows is a part of that line ending.
	afterCR bool
}

// next returns the data of the next complete event. stream must start with the bytes of the
// previous call.
func (s *eventScanner) next(stream []byte) ([]byte, bool) {
	if s.offset == 0 && bytes.HasPrefix(stream, utf8BOM) {
		s.offset = len(utf8BOM)
	}
	for s.offset < len(stream) {
		if s.afterCR {
			s.afterCR = false
			if stream[s.offset] == '\n' {
				s.offset++
				continue
			}
		}
		length := bytes.IndexAny(stream[s.offset:], "\r\n")
		if length < 0 {
			return nil, false
		}
		end := s.offset + length
		line := stream[s.offset:end]
		s.offset, s.afterCR = end+1, stream[end] == '\r'
		if len(line) == 0 {
			if s.started {
				data := s.data
				s.data, s.started = nil, false
				return data, true
			}
			continue
		}
		value, isData := bytes.CutPrefix(line, []byte("data:"))
		if !isData {
			continue
		}
		if s.started {
			s.data = append(s.data, '\n')
		}
		s.data = append(s.data, bytes.TrimPrefix(value, []byte(" "))...)
		s.started = true
	}
	return nil, false
}

// isResponse reports whether document answers the request with requestID. A request of the server
// can have the same identifier, because the client and the server each select their own.
func isResponse(document []byte, requestID any) bool {
	message, err := decodeObject(document)
	if err != nil {
		return false
	}
	if _, isRequest := message["method"]; isRequest {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(message["id"]))
	decoder.UseNumber()
	var identifier any
	if err := decoder.Decode(&identifier); err != nil {
		return false
	}
	switch identifier.(type) {
	case string, json.Number:
		return identifier == requestID
	default:
		return false
	}
}

func parseListingMessage(document []byte, requestID any, paged bool) (listing, error) {
	if !isResponse(document, requestID) {
		return listing{}, errUnusableListing
	}
	message, err := decodeObject(document)
	if err != nil {
		return listing{}, errUnusableListing
	}
	_, failed := message["error"]
	if version, _ := decodeString(message["jsonrpc"]); version != jsonRPCVersion || failed {
		return listing{}, errUnusableListing
	}
	result, err := decodeObject(message["result"])
	if err != nil {
		return listing{}, errUnusableListing
	}
	tools, ok := decodeList(result["tools"])
	if !ok {
		return listing{}, errUnusableListing
	}
	cursor := result["nextCursor"]
	if _, isString := decodeString(cursor); present(cursor) && !isString {
		return listing{}, errUnusableListing
	}

	parsed := listing{complete: !paged && !present(cursor)}
	listed := make(map[string]struct{}, len(tools))
	rejected := make(map[string]struct{})
	for _, raw := range tools {
		tool, err := decodeObject(raw)
		if err != nil {
			return listing{}, errUnusableListing
		}
		definition, valid := parseToolDefinition(tool)
		if definition.name == "" {
			continue
		}
		// Two definitions with one name do not show which one a call uses.
		if _, duplicate := listed[definition.name]; duplicate || !valid {
			rejected[definition.name] = struct{}{}
		}
		listed[definition.name] = struct{}{}
		parsed.definitions = append(parsed.definitions, definition)
	}
	parsed.definitions = slices.DeleteFunc(parsed.definitions, func(definition toolDefinition) bool {
		_, unusable := rejected[definition.name]
		return unusable
	})
	parsed.rejected = slices.Collect(maps.Keys(rejected))
	return parsed, nil
}

// parseToolDefinition returns a definition without a name if the name is not usable.
func parseToolDefinition(tool map[string]json.RawMessage) (toolDefinition, bool) {
	name, _ := decodeString(tool["name"])
	if name == "" || utf8.RuneCountInString(name) > maxToolNameLength {
		return toolDefinition{}, false
	}
	definition := toolDefinition{name: name}
	if raw := tool["description"]; present(raw) {
		description, isString := decodeString(raw)
		if !isString {
			return definition, false
		}
		definition.description = &description
	}
	var err error
	if raw := tool["inputSchema"]; present(raw) {
		if definition.inputSchema, err = canonicalObject(raw); err != nil {
			return definition, false
		}
	}
	if raw := tool["annotations"]; present(raw) {
		if definition.annotations, err = canonicalObject(raw); err != nil {
			return definition, false
		}
	}
	return definition, true
}

// ListingRequest identifies one tools/list request and the authorization that it uses.
type ListingRequest struct {
	Partition    Partition
	TargetServer string
	// RequestID is the JSON-RPC identifier: a string or a json.Number.
	RequestID any
	// Paged reports that the request has a cursor.
	Paged bool
}

// ListingRecorder collects a bounded copy of one tools/list response.
type ListingRecorder struct {
	store       *Store
	request     ListingRequest
	limit       int
	body        []byte
	contentType string
	usable      bool
	eventStream bool
	scanner     eventScanner
	ready       bool
	tooLarge    bool
}

func newListingRecorder(store *Store, request ListingRequest, limit int) *ListingRecorder {
	return &ListingRecorder{store: store, request: request, limit: limit}
}

// Headers records the values of the response headers that show whether the body is readable.
func (r *ListingRecorder) Headers(status, contentType, contentEncoding string) {
	r.contentType = contentType
	r.usable = status == statusOK && (contentEncoding == "" || strings.EqualFold(contentEncoding, "identity"))
	mediaType, _, err := mime.ParseMediaType(contentType)
	r.eventStream = err == nil && mediaType == contentTypeEvents
}

// Write copies one chunk of the response body.
func (r *ListingRecorder) Write(chunk []byte) {
	if r.tooLarge || !r.usable || r.ready {
		return
	}
	if len(chunk) > r.limit-len(r.body) {
		r.tooLarge, r.body = true, nil
		return
	}
	r.body = append(r.body, chunk...)
	if !r.eventStream || !bytes.ContainsAny(chunk, "\r\n") {
		return
	}
	for !r.ready {
		data, ok := r.scanner.next(r.body)
		if !ok {
			return
		}
		r.ready = isResponse(data, r.request.RequestID)
	}
}

// Ready reports whether an event-stream listing already has the complete response event.
func (r *ListingRecorder) Ready() bool { return r.ready }

// finish applies the listing to the store. complete is false if the response ended early.
func (r *ListingRecorder) finish(complete bool) ListingResult {
	if r.request.TargetServer == "" || r.request.Partition == "" {
		return ListingIgnored
	}
	if r.tooLarge {
		r.store.remove(r.request.Partition, r.request.TargetServer)
		return ListingTooLarge
	}
	if r.usable && complete {
		if parsed, err := parseListing(r.contentType, r.body, r.request.RequestID, r.request.Paged); err == nil {
			r.store.apply(r.request.Partition, r.request.TargetServer, parsed)
			return ListingStored
		}
	}
	r.store.remove(r.request.Partition, r.request.TargetServer)
	return ListingNotParsed
}
