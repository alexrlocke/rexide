package proto

import (
	"encoding/json"
	"testing"
)

func TestDecode(t *testing.T) {
	type params struct {
		Name string `json:"name"`
	}
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "an object", raw: `{"name":"x"}`, want: "x"},
		{name: "unknown fields are ignored", raw: `{"name":"x","later":1}`, want: "x"},
		{name: "nothing", raw: ``, want: ""},
		{name: "null", raw: `null`, want: ""},
		{name: "an empty Lua table", raw: ` [] `, want: ""},
		{name: "the wrong type", raw: `{"name":1}`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Decode[params](json.RawMessage(tc.raw))
			if tc.wantErr {
				if e, ok := err.(*Error); !ok || e.Code != CodeBadParams {
					t.Fatalf("err = %v, want bad_params", err)
				}
				return
			}
			if err != nil || got.Name != tc.want {
				t.Fatalf("Decode(%s) = %+v, %v", tc.raw, got, err)
			}
		})
	}
}
