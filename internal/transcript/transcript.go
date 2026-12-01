// Package transcript は Claude Code の会話記録 (~/.claude/projects/<project>/<session>.jsonl) を読む。
//
// 1行が1つの JSON で、type ごとに形が違う。検索に使うのは、人が読む文章だけ:
//   - type=user の message.content (文字列、または type=text のブロック)
//   - type=assistant の message.content のうち type=text のブロック
//
// ツールの呼び出しと結果、thinking、isMeta の行、サブエージェント (isSidechain) の行は読み飛ばす。
package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// Message は会話の1発言。
type Message struct {
	Seq  int
	Role string // "user" または "assistant"
	Time time.Time
	Text string
}

// Session は1つの会話。
type Session struct {
	ID      string
	Project string // 会話を始めたディレクトリ (cwd)
	Title   string // Claude Code が付けた題名 (ai-title)。なければ空
	// ContinuedIn は、この会話を引き継いだ会話の ID。引き継ぎ先は前の発言を写して持つ
	ContinuedIn string
	Started     time.Time
	Ended       time.Time
	Messages    []Message
}

// ErrNoSession は、記録から会話 ID を読み取れなかったことを表す。
var ErrNoSession = errors.New("transcript: sessionId が見つからない")

type line struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"sessionId"`
	Cwd         string          `json:"cwd"`
	Timestamp   string          `json:"timestamp"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	AITitle     string          `json:"aiTitle"`
	ContinuedIn string          `json:"continuedInSessionId"`
	Message     json.RawMessage `json:"message"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Parse は記録を読み、会話を返す。壊れた行は読み飛ばす (書き込み途中の最終行がありうるため)。
func Parse(r io.Reader) (*Session, error) {
	s := &Session{}
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(raw)) > 0 {
			s.add(raw)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if s.ID == "" {
		return nil, ErrNoSession
	}
	return s, nil
}

func (s *Session) add(raw []byte) {
	var l line
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	if s.ID == "" && l.SessionID != "" {
		s.ID = l.SessionID
	}
	if l.Type == "ai-title" && l.AITitle != "" {
		s.Title = l.AITitle // 会話が進むと付け直されるので、最後のものを使う
		return
	}
	if l.Type == "continued-in" && l.ContinuedIn != "" {
		s.ContinuedIn = l.ContinuedIn
		return
	}
	if l.Type != "user" && l.Type != "assistant" {
		return
	}
	if s.Project == "" && l.Cwd != "" {
		s.Project = l.Cwd
	}
	t, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	if !t.IsZero() {
		if s.Started.IsZero() || t.Before(s.Started) {
			s.Started = t
		}
		if t.After(s.Ended) {
			s.Ended = t
		}
	}
	if l.IsMeta || l.IsSidechain || len(l.Message) == 0 {
		return
	}
	var m message
	if json.Unmarshal(l.Message, &m) != nil {
		return
	}
	text := strings.TrimSpace(contentText(m.Content))
	if text == "" {
		return
	}
	s.Messages = append(s.Messages, Message{Seq: len(s.Messages), Role: l.Type, Time: t, Text: text})
}

// contentText は content (文字列、またはブロックの配列) から文章だけを取り出す。
func contentText(c json.RawMessage) string {
	var str string
	if json.Unmarshal(c, &str) == nil {
		return str
	}
	var blocks []block
	if json.Unmarshal(c, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}
