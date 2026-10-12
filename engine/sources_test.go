package engine

import "testing"

func TestParseSources(t *testing.T) {
	body := `{"mapping":{
	 "a":{"message":{"metadata":{"search_result_groups":[
	   {"domain":"www.NYTimes.com","entries":[
	     {"ref_id":{"turn_index":3,"ref_type":"search","ref_index":0},"url":"https://www.nytimes.com/a","title":"A","snippet":"s"},
	     {"ref_id":{"turn_index":3,"ref_type":"search","ref_index":1},"url":"","title":"no url"}]},
	   {"domain":"","entries":[
	     {"ref_id":{"turn_index":3,"ref_type":"news","ref_index":2},"url":"https://bbc.co.uk/x","title":"B"}]}]}}},
	 "b":{"message":null},
	 "c":{"message":{"metadata":{}}}}}`
	got := parseSources(body)
	if len(got) != 2 {
		t.Fatalf("%v", got)
	}
	if s := got["turn3search0"]; s.URL != "https://www.nytimes.com/a" || s.Domain != "nytimes.com" || s.Title != "A" {
		t.Fatalf("%+v", s)
	}
	if s := got["turn3news2"]; s.Domain != "bbc.co.uk" {
		t.Fatalf("domain from the address: %+v", s)
	}
	if parseSources("not json") != nil {
		t.Fatal("bad json gives sources")
	}
}
