package agents

import "testing"

func TestParse(t *testing.T) {
	data := []byte(`[
	  {"pid":1650,"cwd":"/w/a","kind":"interactive","sessionId":"s1","name":"a","status":"idle"},
	  {"pid":64161,"id":"d610d841","cwd":"/w/b","kind":"background","sessionId":"s2","name":"b","status":"idle","state":"blocked"},
	  {"id":"old","kind":"background","state":"done"}
	]`)
	m, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 {
		t.Fatalf("got %d entries, want 2 (entries without sessionId dropped)", len(m))
	}
	if a := m["s1"]; a.Background() || a.PID != 1650 || a.Status != "idle" {
		t.Errorf("s1 = %+v", a)
	}
	if b := m["s2"]; !b.Background() || b.ID != "d610d841" || b.State != "blocked" {
		t.Errorf("s2 = %+v", b)
	}
}
