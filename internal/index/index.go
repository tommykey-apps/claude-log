// Package index は会話の索引を SQLite に持つ。
//
// 全文検索は FTS5 の trigram トークナイザを使う。和文は空白で区切られないので、
// 3文字ずつの組で索引する。trigram は2文字以下の語を引けないため、その場合は LIKE で探す。
package index

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tommykey-apps/claude-log/internal/transcript"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
  id            TEXT PRIMARY KEY,
  project       TEXT NOT NULL,
  title         TEXT NOT NULL,
  started       TEXT NOT NULL,
  ended         TEXT NOT NULL,
  message_count INTEGER NOT NULL,
  continued_in  TEXT NOT NULL DEFAULT ''
);
CREATE VIRTUAL TABLE IF NOT EXISTS messages USING fts5(
  session_id UNINDEXED, seq UNINDEXED, role UNINDEXED, ts UNINDEXED, text,
  tokenize = 'trigram'
);`

// Index は索引の入ったデータベース。
type Index struct{ db *sql.DB }

// Open は path のデータベースを開き、なければ作る。
func Open(path string) (*Index, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite の書き込みは1本ずつ
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("index: スキーマの作成に失敗: %w", err)
	}
	// continued_in のない古い索引に列を足す
	var has int
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('sessions') WHERE name = 'continued_in'`).Scan(&has)
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN continued_in TEXT NOT NULL DEFAULT ''`); err != nil {
			db.Close()
			return nil, fmt.Errorf("index: 列の追加に失敗: %w", err)
		}
	}
	return &Index{db: db}, nil
}

func (x *Index) Close() error { return x.db.Close() }

// Put は会話を索引に入れる。同じ ID の会話があれば置き換える (再開された会話は記録が伸びるため)。
func (x *Index) Put(ctx context.Context, s *transcript.Session) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ?`, s.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (id, project, title, started, ended, message_count, continued_in)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET project=excluded.project, title=excluded.title,
		  started=excluded.started, ended=excluded.ended, message_count=excluded.message_count,
		  continued_in=excluded.continued_in`,
		s.ID, s.Project, s.Title, fmtTime(s.Started), fmtTime(s.Ended), len(s.Messages), s.ContinuedIn); err != nil {
		return err
	}
	st, err := tx.PrepareContext(ctx, `INSERT INTO messages (session_id, seq, role, ts, text) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, m := range s.Messages {
		if _, err := st.ExecContext(ctx, s.ID, m.Seq, m.Role, fmtTime(m.Time), m.Text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Summary は一覧に出す会話の情報。
type Summary struct {
	ID           string
	Project      string
	Title        string
	Started      time.Time
	Ended        time.Time
	MessageCount int
}

// Hit は検索の1件。会話ごとにまとめ、最初に一致した発言の前後を Snippet に入れる。
type Hit struct {
	Summary
	Matches int
	Snippet Snippet
}

// Snippet は一致箇所の前後。画面で Match だけを強調する。
type Snippet struct{ Before, Match, After string }

// Query は検索条件。Text が空なら全件を返す。
type Query struct {
	Text    string
	Project string // 完全一致。空なら絞り込まない
	Oldest  bool   // true なら古い順。既定は新しい順
	Limit   int
	Offset  int
}

// Result は検索結果。Total はページ送り前の件数。
type Result struct {
	Total int
	Hits  []Hit
}

// Search は会話を探す。引き継ぎ先が索引にある会話は、引き継ぎ先と中身が重なるので返さない。
func (x *Index) Search(ctx context.Context, q Query) (*Result, error) {
	sums, err := x.summaries(ctx, q.Project)
	if err != nil {
		return nil, err
	}
	var hits []Hit
	text := strings.TrimSpace(q.Text)
	if text == "" {
		for _, s := range sums {
			hits = append(hits, Hit{Summary: s})
		}
	} else {
		found, err := x.match(ctx, text)
		if err != nil {
			return nil, err
		}
		for _, s := range sums {
			if h, ok := found[s.ID]; ok {
				h.Summary = s
				hits = append(hits, *h)
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if q.Oldest {
			return hits[i].Started.Before(hits[j].Started)
		}
		return hits[i].Started.After(hits[j].Started)
	})
	res := &Result{Total: len(hits)}
	lo, hi := clamp(q.Offset, len(hits)), len(hits)
	if q.Limit > 0 {
		hi = clamp(lo+q.Limit, len(hits))
	}
	res.Hits = hits[lo:hi]
	return res, nil
}

func (x *Index) summaries(ctx context.Context, project string) ([]Summary, error) {
	query := `SELECT id, project, title, started, ended, message_count FROM sessions s
		WHERE NOT EXISTS (SELECT 1 FROM sessions n WHERE n.id = s.continued_in)`
	var args []any
	if project != "" {
		query += ` AND project = ?`
		args = append(args, project)
	}
	rows, err := x.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		var s Summary
		var started, ended string
		if err := rows.Scan(&s.ID, &s.Project, &s.Title, &started, &ended, &s.MessageCount); err != nil {
			return nil, err
		}
		s.Started, s.Ended = parseTime(started), parseTime(ended)
		out = append(out, s)
	}
	return out, rows.Err()
}

// match は text を含む発言を探し、会話 ID ごとにまとめる。
func (x *Index) match(ctx context.Context, text string) (map[string]*Hit, error) {
	var rows *sql.Rows
	var err error
	if utf8.RuneCountInString(text) >= 3 {
		// 全体を1つの語句として探す。" は "" に置き換える (FTS5 の文字列の書き方)
		phrase := `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
		rows, err = x.db.QueryContext(ctx,
			`SELECT session_id, text FROM messages WHERE messages MATCH ? ORDER BY session_id, CAST(seq AS INTEGER)`, phrase)
	} else {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
		rows, err = x.db.QueryContext(ctx,
			`SELECT session_id, text FROM messages WHERE text LIKE ? ESCAPE '\' ORDER BY session_id, CAST(seq AS INTEGER)`, like)
	}
	if err != nil {
		return nil, fmt.Errorf("index: 検索に失敗: %w", err)
	}
	defer rows.Close()
	found := map[string]*Hit{}
	for rows.Next() {
		var id, body string
		if err := rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		h, ok := found[id]
		if !ok {
			h = &Hit{Snippet: makeSnippet(body, text)}
			found[id] = h
		}
		h.Matches++
	}
	return found, rows.Err()
}

// Get は会話を発言つきで返す。なければ nil。
func (x *Index) Get(ctx context.Context, id string) (*transcript.Session, error) {
	var s transcript.Session
	var started, ended string
	err := x.db.QueryRowContext(ctx, `SELECT id, project, title, started, ended FROM sessions WHERE id = ?`, id).
		Scan(&s.ID, &s.Project, &s.Title, &started, &ended)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Started, s.Ended = parseTime(started), parseTime(ended)
	rows, err := x.db.QueryContext(ctx,
		`SELECT seq, role, ts, text FROM messages WHERE session_id = ? ORDER BY CAST(seq AS INTEGER)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m transcript.Message
		var ts string
		if err := rows.Scan(&m.Seq, &m.Role, &ts, &m.Text); err != nil {
			return nil, err
		}
		m.Time = parseTime(ts)
		s.Messages = append(s.Messages, m)
	}
	return &s, rows.Err()
}

// Count は索引にある会話の数を返す。
func (x *Index) Count(ctx context.Context) (int, error) {
	var n int
	err := x.db.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&n)
	return n, err
}

// Projects は索引にあるプロジェクトを名前順に返す。
func (x *Index) Projects(ctx context.Context) ([]string, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT DISTINCT project FROM sessions ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// makeSnippet は body の中で最初に text が現れる箇所と、その前後 40 文字を返す。大文字と小文字は区別しない。
func makeSnippet(body, text string) Snippet {
	const around = 40
	b, t := []rune(body), []rune(strings.ToLower(text))
	lb := []rune(strings.ToLower(body))
	at := -1
	if len(lb) == len(b) { // ToLower で長さが変わる文字があれば位置がずれるので探さない
		at = indexRunes(lb, t)
	}
	if at < 0 {
		end := min(len(b), around*2)
		return Snippet{Before: oneLine(string(b[:end]))}
	}
	start, end := max(0, at-around), min(len(b), at+len(t)+around)
	s := Snippet{
		Before: oneLine(string(b[start:at])),
		Match:  string(b[at : at+len(t)]),
		After:  oneLine(string(b[at+len(t) : end])),
	}
	if start > 0 {
		s.Before = "…" + s.Before
	}
	if end < len(b) {
		s.After += "…"
	}
	return s
}

func indexRunes(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if string(s[i:i+len(sub)]) == string(sub) {
			return i
		}
	}
	return -1
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clamp(v, n int) int { return max(0, min(v, n)) }

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
