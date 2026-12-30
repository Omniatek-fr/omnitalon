package sandbox

import (
	"context"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const recursion = "with recursive c(x) as (select 1 union all select x+1 from c where x<3) select x from c"

func TestSQLRows(t *testing.T) {
	box := openBox(t)
	setup := "create table t(a,b); insert into t values(1,'é'),(2.5,null)"
	got := box.SQL(context.Background(), setup, "select * from t", 30*time.Second)
	if got.State != Passed || !reflect.DeepEqual(got.Rows, [][]any{{int64(1), "é"}, {2.5, nil}}) {
		t.Errorf("%+v", got)
	}
	got = box.SQL(context.Background(), setup, recursion, 30*time.Second)
	if got.State != Passed || !reflect.DeepEqual(got.Rows, [][]any{{int64(1)}, {int64(2)}, {int64(3)}}) {
		t.Errorf("%+v", got)
	}
	// The JSON between the processes keeps 16 and 16.0 apart; a blob is written in hexadecimal.
	got = box.SQL(context.Background(), "", "select 16, 16.0, x'00ff', 1e999, -1e999, 9223372036854775807", 30*time.Second)
	want := [][]any{{int64(16), 16.0, "00ff", inf(1), inf(-1), int64(9223372036854775807)}}
	if got.State != Passed || !reflect.DeepEqual(got.Rows, want) {
		t.Errorf("%+v", got)
	}
	// A database is new for each request.
	if got := box.SQL(context.Background(), "", "select * from t", 30*time.Second); got.State != Failed {
		t.Errorf("a table survived a request: %+v", got)
	}
}

func TestSQLVerdicts(t *testing.T) {
	box := openBox(t)
	for _, tc := range []struct {
		name, setup, query string
		want               State
	}{
		{"several statements", "", "select 1; select 2", Failed},
		{"trailing text", "", "select 1; foo", Failed},
		{"trailing semicolon and comment", "", "select 1; -- end", Passed},
		{"string in double quotes, as in stock SQLite", "create table t(a)", `select a from t where a = "x"`, Passed},
		{"no statement", "", "-- nothing", Failed},
		{"syntax error", "", "selec 1", Failed},
		{"failing setup is not the model's fault", "create table", "select 1", Unscored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := box.SQL(context.Background(), tc.setup, tc.query, 30*time.Second)
			if got.State != tc.want {
				t.Errorf("%+v", got)
			}
		})
	}
}

func TestSQLRefuses(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir) // the child starts here
	box := openBox(t)
	for _, tc := range HostileCases("") {
		if tc.Kind != "sql" {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			got := box.SQL(context.Background(), HostileSQLSetup, tc.Code, tc.Timeout)
			if got.State != tc.Want || got.Err == "" || !strings.Contains(got.Err, tc.Reason) {
				t.Errorf("%+v, want %s because of %q", got, tc.Want, tc.Reason)
			}
		})
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("files in the working directory: %v, %v", left, err)
	}
}

func TestSQLLimits(t *testing.T) {
	box := openBox(t)
	ctx := context.Background()

	begin := time.Now()
	got := box.SQL(ctx, "", "with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c", 2*time.Second)
	if got.State != TimedOut || time.Since(begin) > 4*time.Second {
		t.Errorf("%+v after %v", got, time.Since(begin))
	}
	// The box goes on after a timeout.
	if got := box.SQL(ctx, "", "select 1", 30*time.Second); got.State != Passed {
		t.Errorf("after the timeout: %+v", got)
	}

	got = box.SQL(ctx, "", "with recursive c(x) as (select 1 union all select x+1 from c where x<10001) select x from c", 30*time.Second)
	if got.State != Failed || !strings.Contains(got.Err, "trop de lignes") || got.Rows != nil {
		t.Errorf("10 001 rows: %+v", got)
	}
	got = box.SQL(ctx, "", "with recursive c(x) as (select 1 union all select x+1 from c where x<10000) select x from c", 30*time.Second)
	if got.State != Passed || len(got.Rows) != 10000 {
		t.Errorf("10 000 rows: %s %s %d", got.State, got.Err, len(got.Rows))
	}
	got = box.SQL(ctx, "", "select randomblob(500000000)", 30*time.Second)
	if got.State != Failed || got.Err == "" {
		t.Errorf("huge blob: %+v", got)
	}
	// The cap counts the bytes sent, once.
	got = box.SQL(ctx, "", "select hex(zeroblob(400000)), zeroblob(100000)", 30*time.Second)
	if got.State != Passed {
		t.Errorf("1 000 000 bytes: %s %s", got.State, got.Err)
	}
	got = box.SQL(ctx, "", "with recursive c(x) as (select 1 union all select x+1 from c where x<9000) select hex(randomblob(2000000)) from c limit 3", 30*time.Second)
	if got.State != Failed || got.Err == "" {
		t.Errorf("huge result: %+v", got)
	}
}

func inf(sign int) float64 { return math.Inf(sign) }

func TestSQLNeedsNoTemporaryFile(t *testing.T) {
	t.Chdir(t.TempDir())
	box := openBox(t)
	got := box.SQL(context.Background(), "", "with recursive c(x) as (select 1 union all select x+1 from c where x<300000) select count(distinct x) from c", 30*time.Second)
	if got.State != Passed || !reflect.DeepEqual(got.Rows, [][]any{{int64(300000)}}) {
		t.Errorf("%s %s %v", got.State, got.Err, got.Rows)
	}
}

// Without its memory setting, SQLite asks for a temporary file, which it cannot have: the query is not at fault.
func TestSQLFileErrorIsUnscored(t *testing.T) {
	var s sqlSession
	if rep := s.setup(context.Background(), request{TimeoutMS: 10_000}); rep.State != Passed {
		t.Fatal(rep.Log)
	}
	s.conn.SetAuthorizer(nil)
	if err := s.conn.Exec("PRAGMA temp_store=file"); err != nil {
		t.Fatal(err)
	}
	rep := s.query(context.Background(), request{TimeoutMS: 30_000,
		Code: "with recursive c(x) as (select 1 union all select x+1 from c where x<300000) select count(distinct x) from c"})
	if rep.State != Unscored {
		t.Errorf("%s %s", rep.State, rep.Log)
	}
}

func TestSQLMemoryExhaustion(t *testing.T) {
	box := openBox(t)
	ctx := context.Background()
	ok := func(when string) {
		t.Helper()
		if got := box.SQL(ctx, "create table t(a); insert into t values(1)", "select a from t", 30*time.Second); got.State != Passed {
			t.Errorf("%s: SQL %+v", when, got)
		}
		expect(t, box.Python(ctx, "def f(): return 1", "assert f() == 1", 60*time.Second), Passed)
	}
	ok("before")
	columns := strings.Repeat("zeroblob(16000000),", 19) + "zeroblob(16000000)"
	for name, query := range map[string]string{
		"20 big columns":           "select " + columns,
		"one big value, many rows": "with recursive c(x) as (select 1 union all select x+1 from c where x<100) select hex(zeroblob(7000000)) from c",
	} {
		got := box.SQL(ctx, "", query, 30*time.Second)
		if got.State != Failed || got.Err == "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A setup that runs out of memory is a problem of ours.
	setup := "create table z(a); insert into z select zeroblob(16000000) from (with recursive c(x) as (select 1 union all select x+1 from c where x<40) select x from c)"
	if got := box.SQL(ctx, setup, "select 1", 60*time.Second); got.State != Unscored {
		t.Errorf("setup: %+v", got)
	}
	ok("after")
}

func TestSQLSetupHasItsOwnDeadline(t *testing.T) {
	old := sqlSetupTimeout
	sqlSetupTimeout = time.Second
	defer func() { sqlSetupTimeout = old }()
	box := openBox(t)
	setup := "create table z(a); insert into z with recursive c(x) as (select 1 union all select x+1 from c) select x from c"
	if got := box.SQL(context.Background(), setup, "select 1", 30*time.Second); got.State != Unscored {
		t.Errorf("%+v", got)
	}
	// The query has all its time even after a setup that took most of the delay of the setup.
	if got := box.SQL(context.Background(), "", "select 1", 30*time.Second); got.State != Passed {
		t.Errorf("%+v", got)
	}
}

func TestSQLRefusesNul(t *testing.T) {
	box := openBox(t)
	if got := box.SQL(context.Background(), "", "select 1\x00; select 2", 30*time.Second); got.State != Failed {
		t.Errorf("%+v", got)
	}
}
