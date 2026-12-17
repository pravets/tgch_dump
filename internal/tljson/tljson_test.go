package tljson

import (
	"encoding/json"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tdp"
	"github.com/gotd/td/tg"
)

func TestMarshalMessageWithRich(t *testing.T) {
	msg := &tg.Message{
		ID:      42,
		Date:    1700000000,
		Message: "hello",
		RichMessage: tg.RichMessage{
			Blocks: []tg.PageBlockClass{
				&tg.PageBlockParagraph{Text: &tg.TextBold{Text: &tg.TextPlain{Text: "B"}}},
			},
		},
	}
	data, err := Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["@type"] != "message" {
		t.Fatalf("@type = %v", got["@type"])
	}
	if got["id"].(float64) != 42 {
		t.Fatalf("id = %v", got["id"])
	}
	rm, ok := got["rich_message"].(map[string]any)
	if !ok {
		t.Fatalf("no rich_message: %s", data)
	}
	blocks := rm["blocks"].([]any)
	para := blocks[0].(map[string]any)
	if para["@type"] != "pageBlockParagraph" {
		t.Fatalf("block @type = %v", para["@type"])
	}
	text := para["text"].(map[string]any)
	if text["@type"] != "textBold" {
		t.Fatalf("text @type = %v", text["@type"])
	}
}

func TestMarshalValueStruct(t *testing.T) {
	msg := tg.Message{ID: 7}
	data, err := Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["@type"] != "message" {
		t.Fatalf("@type = %v", got["@type"])
	}
	if _, ok := got["id"]; !ok {
		t.Fatalf("missing id key: %s", data)
	}
}

func TestMarshalInt64AsString(t *testing.T) {
	photo := &tg.Photo{ID: 1234567890123, Date: 1700000000}
	data, err := Marshal(photo)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(data, &got)
	if got["id"] != "1234567890123" {
		t.Fatalf("int64 id must be string, got %#v", got["id"])
	}
}

type int128Box struct {
	Value bin.Int128
}

func (b *int128Box) TypeInfo() tdp.Type {
	return tdp.Type{
		Name: "int128Box",
		Fields: []tdp.Field{
			{Name: "Value", SchemaName: "value"},
		},
	}
}

func TestMarshalInt128AsHex(t *testing.T) {
	box := &int128Box{Value: bin.Int128{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0, 0, 0, 0, 0, 0, 0, 0x7f}}
	data, err := Marshal(box)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["value"] != "0123456789abcdef000000000000007f" {
		t.Fatalf("int128 must be hex, got %#v", got["value"])
	}
}
