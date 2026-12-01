package transcript

import (
	"strings"
	"testing"
)

const sample = `{"type":"permission-mode","sessionId":"s1"}
{"type":"user","sessionId":"s1","cwd":"/home/u/app","timestamp":"2026-12-01T00:00:01Z","message":{"role":"user","content":"VPC の設定を確認して"}}
{"type":"user","sessionId":"s1","cwd":"/home/u/app","timestamp":"2026-12-01T00:00:02Z","isMeta":true,"message":{"role":"user","content":"<system-reminder>無視する</system-reminder>"}}
{"type":"assistant","sessionId":"s1","cwd":"/home/u/app","timestamp":"2026-12-01T00:00:03Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"考え中"},{"type":"text","text":"サブネットがありません"},{"type":"tool_use","name":"Bash"}]}}
{"type":"user","sessionId":"s1","cwd":"/home/u/app","timestamp":"2026-12-01T00:00:04Z","message":{"role":"user","content":[{"type":"tool_result","content":"出力"}]}}
{"type":"ai-title","aiTitle":"古い題名","sessionId":"s1"}
{"type":"assistant","sessionId":"s1","cwd":"/home/u/app","timestamp":"2026-12-01T00:00:05Z","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"サブエージェント"}]}}
{"type":"ai-title","aiTitle":"VPC の確認","sessionId":"s1"}
{"type":"continued-in","sessionId":"s1","continuedInSessionId":"s2"}
{"type":"user","sessionId":"s1","timestamp":"2026-12-01T00:00:0`

func TestParse(t *testing.T) {
	s, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "s1" || s.Project != "/home/u/app" || s.Title != "VPC の確認" || s.ContinuedIn != "s2" {
		t.Errorf("ID=%q Project=%q Title=%q ContinuedIn=%q", s.ID, s.Project, s.Title, s.ContinuedIn)
	}
	if len(s.Messages) != 2 {
		t.Fatalf("Messages = %d 件、2 件のはず: %+v", len(s.Messages), s.Messages)
	}
	if s.Messages[0].Role != "user" || s.Messages[0].Text != "VPC の設定を確認して" {
		t.Errorf("0: %+v", s.Messages[0])
	}
	if s.Messages[1].Role != "assistant" || s.Messages[1].Text != "サブネットがありません" {
		t.Errorf("1: %+v", s.Messages[1])
	}
	if got := s.Ended.Format("15:04:05"); got != "00:00:05" {
		t.Errorf("Ended = %s", got)
	}
}

func TestParseNoSession(t *testing.T) {
	if _, err := Parse(strings.NewReader(`{"type":"mode"}` + "\n")); err != ErrNoSession {
		t.Errorf("err = %v", err)
	}
}
