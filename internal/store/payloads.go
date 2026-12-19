package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// Payloads are retained for the database lifetime, even after schedule pruning.
// Digests are shared by schedules, runs, receipts and immutable audit details;
// deleting a schedule proves no ownership of its blobs. Unreferenced blobs cost
// disk until a future schema supplies complete reference accounting.

// payloadCodec is the single storage codec and resolver. Only the named contract
// fields are traversed; authored Workflow JSON is opaque. Splicing raw values
// preserves audit Details byte for byte, and therefore preserves the audit chain.
func storePayloadJSON(ctx context.Context, tx *sql.Tx, body []byte, kind string) ([]byte, error) {
	return (payloadCodec{ctx: ctx, tx: tx, store: true}).json(body, kind)
}

func resolvePayloadJSON(ctx context.Context, tx *sql.Tx, body []byte, kind string) ([]byte, error) {
	return (payloadCodec{ctx: ctx, tx: tx}).json(body, kind)
}

func (c payloadCodec) json(body []byte, kind string) ([]byte, error) {
	// Unreadable historical admissions remain unreadable; metadata projections
	// and schema upgrades must still preserve that history.
	if !json.Valid(body) {
		return body, nil
	}
	c.values = make(map[string][]byte)
	return c.value(body, kind)
}

type payloadCodec struct {
	ctx       context.Context
	tx        *sql.Tx
	store     bool
	values    map[string][]byte
	reference func(string, []byte) error
}

func (c payloadCodec) value(body []byte, path string) ([]byte, error) {
	if path == "receive.Runs.[].Actions.[].details" {
		return c.details(body)
	}
	export := path == "admission.source_bindings.[].export" || path == "audit.sources.[].export"
	if export || path == "admission.workflow" {
		return c.payload(body, path)
	}
	return c.children(body, path)
}

func (c payloadCodec) details(body []byte) ([]byte, error) {
	var details string
	if err := json.Unmarshal(body, &details); err != nil {
		return nil, undecodable(receiveRecord, err)
	}
	resolved, err := c.value([]byte(details), "audit")
	if err != nil {
		return nil, err
	}
	if bytes.Equal(resolved, []byte(details)) {
		return body, nil
	}
	return json.Marshal(string(resolved))
}

func (c payloadCodec) payload(body []byte, path string) ([]byte, error) {
	var ref struct {
		Digest string `json:"$payload"`
	}
	if err := json.Unmarshal(body, &ref); err != nil {
		return nil, undecodable(payloadRecord(path), err)
	}
	if ref.Digest != "" {
		return c.referencedPayload(body, ref.Digest)
	}
	if bytes.Equal(body, []byte("null")) {
		return body, nil
	}
	if !c.store {
		return nil, inlinePayload(path)
	}
	// PreparedAdmission sorts keys; audit uses the Export wire encoder. Both
	// share one blob. Only audit needs to preserve the original lexical encoding.
	if path == "admission.source_bindings.[].export" {
		var value sourcecontract.Export
		if err := json.Unmarshal(body, &value); err != nil {
			return nil, undecodable(payloadRecord(path), err)
		}
		var err error
		body, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	}
	digest := hashBytes(body)
	if _, ok := c.values[digest]; !ok {
		if _, err := c.tx.ExecContext(c.ctx, `INSERT INTO payloads VALUES(?,?) ON CONFLICT(digest) DO NOTHING`, digest, body); err != nil {
			return nil, databaseError(err)
		}
		c.values[digest] = body
	}
	return json.Marshal(struct {
		Digest string `json:"$payload"`
	}{digest})
}

func (c payloadCodec) resolve(digest string) ([]byte, error) {
	if value, ok := c.values[digest]; ok {
		return value, nil
	}
	var value []byte
	if err := c.tx.QueryRowContext(c.ctx, `SELECT value FROM payloads WHERE digest=?`, digest).Scan(&value); err != nil {
		return nil, refuse(corrupt, err)
	}
	if hashBytes(value) != digest {
		return nil, refuse(corrupt, nil)
	}
	c.values[digest] = value
	return value, nil
}

func (c payloadCodec) children(body []byte, path string) ([]byte, error) {
	if !payloadBranch(path) || !compoundJSON(body) {
		return body, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil {
		return nil, undecodable(payloadRecord(path), err)
	}
	object := token == json.Delim('{')
	var out bytes.Buffer
	offset := 0
	for decoder.More() {
		key := "[]"
		if object {
			token, err := decoder.Token()
			if err != nil {
				return nil, undecodable(payloadRecord(path), err)
			}
			key = token.(string)
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, undecodable(payloadRecord(path), err)
		}
		end := int(decoder.InputOffset())
		start := end - len(raw)
		value, err := c.value(raw, path+"."+key)
		if err != nil {
			return nil, err
		}
		out.Write(body[offset:start])
		out.Write(value)
		offset = end
	}
	if _, err := decoder.Token(); err != nil {
		return nil, undecodable(payloadRecord(path), err)
	}
	out.Write(body[offset:])
	return out.Bytes(), nil
}

// payloadRecord names the record a payload path belongs to.
func payloadRecord(path string) storedRecord {
	switch strings.SplitN(path, ".", 2)[0] {
	case "audit":
		return auditRecord
	case "receive":
		return receiveRecord
	}
	return admissionRecord
}

// An inline payload predates digest references: the record has an older format.
func inlinePayload(path string) error {
	code, reason, remedy := message(recordFormat)
	err := publicerr.New(code, fmt.Sprintf(reason, payloadRecord(path)), remedy, nil)
	err.Detail = "Inline payload at " + path + "; a digest reference is required."
	return err
}

// Ignore unrelated JSON and scalar fields without decoding their contents.
func payloadBranch(path string) bool {
	for _, prefix := range []string{"admission.workflow", "admission.source_bindings.[].export", "audit.sources.[].export", "receive.Runs.[].Actions.[].details"} {
		if strings.HasPrefix(prefix, path+".") {
			return true
		}
	}
	return false
}

func compoundJSON(body []byte) bool {
	body = bytes.TrimSpace(body)
	return len(body) > 0 && (body[0] == '{' || body[0] == '[')
}

func (c payloadCodec) referencedPayload(body []byte, digest string) ([]byte, error) {
	if c.store {
		return body, nil
	}
	value, err := c.resolve(digest)
	if err != nil {
		return nil, err
	}
	if c.reference != nil {
		return body, c.reference(digest, value)
	}
	return value, nil
}
