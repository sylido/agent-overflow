package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// bigThreadRowsPerTurn is the row count seedBigThread writes per turn: a
// user ask, a thinking row, two tool launches with their completions and a
// long assistant reply. The middle five form one activity run.
const bigThreadRowsPerTurn = 7

// seedBigThread writes one thread of turns turns into s, each shaped like
// a real agent turn, and returns every row id in timeline order.
func seedBigThread(tb testing.TB, s *Store, thread string, turns int) []string {
	tb.Helper()
	if err := s.CreateThread(makeThread(thread, "claude")); err != nil {
		tb.Fatal(err)
	}
	reply := strings.Repeat("A long assistant reply line with code and prose. ", 40)
	ids := make([]string, 0, turns*bigThreadRowsPerTurn)
	for turn := range turns {
		completed := int64(turn + 2)
		if err := s.InsertTurn(Turn{TurnID: fmt.Sprintf("%s:%d", thread, turn), ThreadID: thread, TurnIndex: turn, StartedAt: int64(turn + 1), CompletedAt: &completed}); err != nil {
			tb.Fatal(err)
		}
		id := func(i int) string { return fmt.Sprintf("%s-%06d-%d", thread, turn, i) }
		rows := []Item{
			{Kind: "user_text", Role: "user", Summary: fmt.Sprintf("Question %d about the code", turn)},
			{Kind: "thinking", Role: "assistant", Summary: "Thinking about the question."},
			{Kind: "tool_call", Role: "assistant", ToolName: "Read", Summary: "Read file.go"},
			{Kind: "tool_completion", Role: "assistant", ToolName: "Read", CompletionOf: id(2), Summary: "ok"},
			{Kind: "tool_call", Role: "assistant", ToolName: "Bash", Summary: "go test ./..."},
			{Kind: "tool_completion", Role: "assistant", ToolName: "Bash", CompletionOf: id(4), Summary: "PASS"},
			{Kind: "assistant_text", Role: "assistant", Summary: reply},
		}
		for i, row := range rows {
			row.ID, row.ThreadID, row.TurnIndex, row.ItemIndex = id(i), thread, turn, i
			row.Status, row.Meta, row.CreatedAt, row.UpdatedAt = "completed", "{}", int64(turn+1), int64(turn+1)
			if err := s.InsertItem(row); err != nil {
				tb.Fatal(err)
			}
			ids = append(ids, row.ID)
		}
	}
	return ids
}

// BenchmarkBigThreadOpen times the reads a pane issues when it opens a
// thread, at three thread sizes, so a read whose cost grows with the
// thread instead of with the window shows up as a slope.
//
//	make go-test GO_TEST_TAGS=nogui GO_TEST_PKGS=./internal/store GO_TEST_FLAGS='-run NONE -bench BigThreadOpen -benchtime 20x'
func BenchmarkBigThreadOpen(b *testing.B) {
	const thread = "big"
	for _, turns := range []int{150, 1_500, 6_000} {
		path := filepath.Join(b.TempDir(), "store.sqlite")
		if err := copyTestStoreTemplate(b, path); err != nil {
			b.Fatal(err)
		}
		s := openTestStore(b, path)
		seedBigThread(b, s, thread, turns)
		reads := []struct {
			name string
			run  func() error
		}{
			{"SyncThreadWindow tail", func() error {
				out, err := s.SyncThreadWindow(context.Background(), thread, "", 200, 30, HistoryStamp{}, nil, TimelineSelection{}, MembersOnSight)
				if err == nil && (out.Page == nil || len(out.Page.Items) == 0) {
					err = fmt.Errorf("no page")
				}
				return err
			}},
			{"UserMessageTicks", func() error { _, err := s.ListThreadUserMessageTicks(thread, TimelineSelection{}); return err }},
			{"UserMessageHistory", func() error { _, err := s.ListThreadUserMessageHistory(thread, 50); return err }},
			{"RecentTurns", func() error { _, err := s.ListRecentTurns(thread, 5); return err }},
		}
		for _, read := range reads {
			b.Run(fmt.Sprintf("%d rows/%s", turns*bigThreadRowsPerTurn, read.name), func(b *testing.B) {
				for b.Loop() {
					if err := read.run(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// TestBigThreadOpensOnItsTailAndPagesOlderWhole opens a thread far larger
// than one page: the first read ships only the newest rows, and paging
// older from it returns every row exactly once, in order.
func TestBigThreadOpensOnItsTailAndPagesOlderWhole(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	const thread, budget = "big-open", 200
	ids := seedBigThread(t, s, thread, 300)

	open, err := s.SyncThreadWindow(t.Context(), thread, "", budget, 30, HistoryStamp{}, nil, TimelineSelection{}, MembersOnSight)
	if err != nil {
		t.Fatal(err)
	}
	page := open.Page
	if page == nil {
		t.Fatal("open returned no page")
	}
	// A unit that crosses the budget is admitted whole; a run here is 5 rows.
	if n := len(page.Items); n == 0 || n >= budget+bigThreadRowsPerTurn {
		t.Fatalf("open shipped %d rows; want the tail, about %d", n, budget)
	}
	if last := page.Items[len(page.Items)-1].ID; last != ids[len(ids)-1] {
		t.Fatalf("open ends at %s; want the newest row %s", last, ids[len(ids)-1])
	}
	if !page.HasMoreOlder || page.HasMoreNewer {
		t.Fatalf("open hasMoreOlder=%v hasMoreNewer=%v; want true, false", page.HasMoreOlder, page.HasMoreNewer)
	}

	got := itemIDs(page.Items)
	for pages := 1; page.HasMoreOlder; pages++ {
		if pages > len(ids) {
			t.Fatal("paging older never reached the first row")
		}
		older, err := s.ListItemsBeforeCursor(t.Context(), thread, page.OldestCursor, budget, 30, TimelineSelection{}, MembersOnSight)
		if err != nil {
			t.Fatal(err)
		}
		if len(older.Items) == 0 {
			t.Fatal("an older page with more history shipped nothing")
		}
		got = append(itemIDs(older.Items), got...)
		page = &older
	}
	if len(got) != len(ids) {
		t.Fatalf("pages returned %d rows; want %d", len(got), len(ids))
	}
	for i := range ids {
		if got[i] != ids[i] {
			t.Fatalf("row %d is %s; want %s (a gap or a duplicate)", i, got[i], ids[i])
		}
	}
}

// TestSmallThreadOpensWhole opens a thread smaller than one page: the
// first read ships every row and reports no older history.
func TestSmallThreadOpensWhole(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	const thread = "small-open"
	ids := seedBigThread(t, s, thread, 20)

	open, err := s.SyncThreadWindow(t.Context(), thread, "", 200, 30, HistoryStamp{}, nil, TimelineSelection{}, MembersOnSight)
	if err != nil {
		t.Fatal(err)
	}
	if open.Page == nil {
		t.Fatal("open returned no page")
	}
	got := itemIDs(open.Page.Items)
	if strings.Join(got, ",") != strings.Join(ids, ",") || open.Page.HasMoreOlder {
		t.Fatalf("open shipped %d of %d rows, hasMoreOlder=%v; want all, false", len(got), len(ids), open.Page.HasMoreOlder)
	}
}
