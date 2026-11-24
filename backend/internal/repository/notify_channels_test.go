package repository

import (
	"reflect"
	"testing"
)

func TestChannelsCodec(t *testing.T) {
	if got := EncodeChannels(nil); got != "[]" {
		t.Fatalf("nil 应编码为 [] ，得到 %s", got)
	}
	if got := EncodeChannels([]string{" feishu ", "email", "feishu", ""}); got != `["feishu","email"]` {
		t.Fatalf("应去空白去重保序，得到 %s", got)
	}
	cases := map[string][]string{
		"":                     {},
		"not json":             {},
		`["telegram","email"]`: {"telegram", "email"},
	}
	for in, want := range cases {
		if got := DecodeChannels(in); !reflect.DeepEqual(got, want) {
			t.Errorf("DecodeChannels(%q) = %v, want %v", in, got, want)
		}
	}
}
