package strictjson

import "testing"

type exactItem struct {
	Name *string `json:"name"`
}

type exactDocument struct {
	Title string      `json:"title"`
	Count int         `json:"count"`
	Note  string      `json:"note,omitempty"`
	Items []exactItem `json:"items"`
	Open  any         `json:"open,omitempty"`
}

func TestExactRequiresTheDocumentedMembers(t *testing.T) {
	for raw, valid := range map[string]bool{
		`{"title":"","count":0,"items":[]}`:                                       true,
		`{"title":"a","count":1,"items":[{"name":null}],"note":""}`:               true,
		`{"title":"a","count":1,"items":[{"name":"b"}],"open":{"x":[1,null,{}]}}`: true,
		`{"count":0,"items":[]}`:                                                  false,
		`{"title":"a","items":[]}`:                                                false,
		`{"title":null,"count":0,"items":[]}`:                                     false,
		`{"Title":"a","count":0,"items":[]}`:                                      false,
		`{"title":"a","count":0,"items":[{}]}`:                                    false,
		`{"title":"a","count":0,"items":[null]}`:                                  false,
		`{"title":"a","count":0,"items":[],"extra":1}`:                            false,
		`{"title":"a","count":0,"items":[{"name":"b","extra":1}]}`:                false,
		`{"title":"a","count":"0","items":[]}`:                                    false,
		`{"title":"a","count":0,"items":[]}{}`:                                    false,
		`{"title":"a","count":0,"items":[]`:                                       false,
		`null`:                                                                    false, `[]`: false, ``: false,
	} {
		var document exactDocument
		if err := Exact([]byte(raw), &document); (err == nil) != valid {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
