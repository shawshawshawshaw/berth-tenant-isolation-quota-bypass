package berth

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// scriptLine is one call of a script.
type scriptLine struct {
	As   string          `json:"as"`
	Do   string          `json:"do"`
	Args json.RawMessage `json:"args"`
}

var scriptCalls = map[string]func([]byte) (Request, error){
	"AddTenant":       decodeRequest[AddTenant],
	"SetTenant":       decodeRequest[SetTenant],
	"MoveTenant":      decodeRequest[MoveTenant],
	"AddNode":         decodeRequest[AddNode],
	"SetNode":         decodeRequest[SetNode],
	"RemoveNode":      decodeRequest[RemoveNode],
	"AddNamespace":    decodeRequest[AddNamespace],
	"SetQuota":        decodeRequest[SetQuota],
	"MoveNamespace":   decodeRequest[MoveNamespace],
	"RemoveNamespace": decodeRequest[RemoveNamespace],
	"Finish":          decodeRequest[Finish],
	"Submit":          decodeRequest[Submit],
	"Resize":          decodeRequest[Resize],
	"Bind":            decodeRequest[Bind],
	"Delete":          decodeRequest[Delete],
	"SetWorkload":     decodeRequest[SetWorkload],
	"RemoveWorkload":  decodeRequest[RemoveWorkload],
	"GetPod":          decodeRequest[GetPod],
	"ListPods":        decodeRequest[ListPods],
	"ListNodes":       decodeRequest[ListNodes],
	"ListEvents":      decodeRequest[ListEvents],
	"GetUsage":        decodeRequest[GetUsage],
	"Explain":         decodeRequest[Explain],
}

// RunScript makes the calls of a script, one JSON object per line, on a new
// cluster and writes one line of outcome for each. Empty lines and lines
// starting with # are skipped. A line that cannot be understood stops the
// script; a call that fails does not.
func RunScript(in io.Reader, out io.Writer) error {
	c := New()
	lines := bufio.NewReader(in)
	for number := 1; ; number++ {
		line, readErr := lines.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			return fmt.Errorf("line %d: %w", number, readErr)
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] != '#' {
			who, req, err := parseLine(line)
			if err != nil {
				return fmt.Errorf("line %d: %w", number, err)
			}
			if err := call(c, who, req, out); err != nil {
				return fmt.Errorf("line %d: %w", number, err)
			}
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

func parseLine(line []byte) (Caller, Request, error) {
	var l scriptLine
	if err := decodeStrict(line, &l); err != nil {
		return Caller{}, nil, err
	}
	decode := scriptCalls[l.Do]
	if decode == nil {
		return Caller{}, nil, fmt.Errorf("unknown call %q", l.Do)
	}
	req, err := decode(l.Args)
	return Caller{Tenant: l.As}, req, err
}

// decodeRequest reads the arguments of one kind of request; they may be left
// out if there is nothing to say.
func decodeRequest[R Request](args []byte) (Request, error) {
	var r R
	if len(args) == 0 {
		return r, nil
	}
	err := decodeStrict(args, &r)
	return r, err
}

// decodeStrict reads exactly one JSON value without unknown fields.
func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("more than one JSON value")
	}
	return nil
}

// call makes one call and prints its outcome. It fails only if printing does.
func call(c *Cluster, who Caller, req Request, out io.Writer) error {
	reply, err := c.Do(who, req)
	switch {
	case err != nil:
		_, err = fmt.Fprintf(out, "error: %v\n", err)
	case reply == nil:
		_, err = fmt.Fprintln(out, "ok")
	default:
		err = json.NewEncoder(out).Encode(reply)
	}
	return err
}
