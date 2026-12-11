// journeywire clones typed product definitions for the equipment enhancement data builder.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

type edit struct {
	Path  string
	Old   json.RawMessage
	Value json.RawMessage
}

type variant struct {
	Source int
	ID     int
	Edits  []edit
}

func setField(node *proto.Value, change edit) error {
	for i, name := range strings.Split(change.Path, ".") {
		if node == nil {
			return fmt.Errorf("missing object for %s", change.Path)
		}
		var field *proto.Field
		for _, meta := range wiregen.ClassMeta[node.Class].Fields {
			if meta.Name == name {
				field = &node.Fields[meta.Idx]
				break
			}
		}
		if field == nil {
			return fmt.Errorf("unknown %s in %s", name, node.Class)
		}
		if i < strings.Count(change.Path, ".") {
			node = field.Val
			continue
		}
		switch field.Op {
		case "U32":
			var old, next uint64
			if json.Unmarshal(change.Old, &old) != nil || json.Unmarshal(change.Value, &next) != nil || field.Num == nil || *field.Num != old || next > 0xffffffff {
				return fmt.Errorf("incorrect integer edit for %s", change.Path)
			}
			field.Num = &next
		case "STR":
			var old, next string
			if json.Unmarshal(change.Old, &old) != nil || json.Unmarshal(change.Value, &next) != nil || field.Str == nil || *field.Str != old || len(next) >= 255 {
				return fmt.Errorf("incorrect string edit for %s", change.Path)
			}
			field.Str = &next
		default:
			return fmt.Errorf("unexpected %s field for %s", field.Op, change.Path)
		}
	}
	return nil
}

func run(raw, plan []byte) ([]byte, error) {
	var variants []variant
	if err := json.Unmarshal(plan, &variants); err != nil {
		return nil, err
	}
	if len(variants) == 0 || len(raw) < 7 || string(raw[:5]) != "\x03\x03394" {
		return nil, errors.New("invalid product catalog or empty variant list")
	}
	table := wiregen.Table()
	count := int(binary.LittleEndian.Uint16(raw[5:]))
	base := variants[0].ID
	if count != base && count < base+len(variants) || base+len(variants) > 65535 {
		return nil, fmt.Errorf("conflicting product ranges: catalog %d, new IDs %d..%d", count, base, base+len(variants)-1)
	}
	starts := make([]int, count+1)
	starts[0] = 7
	for i := range count {
		_, next, err := proto.DecodeValue(raw, starts[i], table)
		if err != nil {
			return nil, err
		}
		starts[i+1] = next
	}
	if starts[count] != len(raw) {
		return nil, errors.New("unexpected trailing product data")
	}
	out := append([]byte(nil), raw...)
	for i, item := range variants {
		if item.ID != base+i || item.Source < 0 || item.Source >= base {
			return nil, fmt.Errorf("invalid allocation at %d", item.ID)
		}
		rec, _, err := proto.DecodeValue(raw, starts[item.Source], table)
		if err != nil {
			return nil, err
		}
		for _, change := range item.Edits {
			if err := setField(rec, change); err != nil {
				return nil, fmt.Errorf("product %d cloned from %d: %w", item.ID, item.Source, err)
			}
		}
		payload, err := proto.EncodeValue(rec, table)
		if err != nil {
			return nil, err
		}
		if count == base {
			out = append(out, payload...)
		} else if !bytes.Equal(raw[starts[item.ID]:starts[item.ID+1]], payload) {
			return nil, fmt.Errorf("existing product %d differs from its definition", item.ID)
		}
	}
	if count == base {
		binary.LittleEndian.PutUint16(out[5:], uint16(base+len(variants)))
	}
	return out, nil
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: journeywire decoded-products variants.json output")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	plan, err := os.ReadFile(os.Args[2])
	if err != nil {
		panic(err)
	}
	out, err := run(raw, plan)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(os.Args[3], out, 0600); err != nil {
		panic(err)
	}
}
