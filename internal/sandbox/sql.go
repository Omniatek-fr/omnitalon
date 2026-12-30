package sandbox

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// sqlSetupTimeout is the time of the setup script, which is not the model's: it is a variable for the tests.
var sqlSetupTimeout = 10 * time.Second

// Rows is the answer of a query. Cells are int64, float64, string (a blob is written in hexadecimal) or nil.
type Rows struct {
	State State // Passed when the query ran
	Rows  [][]any
	Err   string
}

const (
	sqlMaxRows   = 10_000
	sqlMaxBytes  = 1 << 20     // JSON of all the cells: the reply is one line, bounded by maxReply
	sqlMaxHeap   = 256 << 20   // SQLite memory
	sqlMaxLength = 16 << 20    // one string, blob or statement
	sqlGrace     = time.Second // time left to the child to answer after the interruption, before the parent kills it
)

// SQL runs setup, then one query written by a model, on a new database that lives in memory. The query can only read.
//
// setup is ours, not the model's: when it fails or takes more than sqlSetupTimeout, the result is Unscored. A query that
// does not return in time is interrupted at timeout; the child is killed one second later if it does not answer.
// SQL does not wait for Python.
func (b *Box) SQL(ctx context.Context, setup, query string, timeout time.Duration) Rows {
	b.mu.Lock()
	defer b.mu.Unlock()
	res, _ := b.askLocked(ctx, request{Kind: "sql-setup", Setup: setup, TimeoutMS: sqlSetupTimeout.Milliseconds()}, sqlSetupTimeout, sqlGrace)
	if res.State != Passed {
		// Whoever stops the setup, the model is not at fault.
		return Rows{State: Unscored, Err: res.Log}
	}
	res, rep := b.askLocked(ctx, request{Kind: "sql", Code: query, TimeoutMS: timeout.Milliseconds()}, timeout, sqlGrace)
	out := Rows{State: res.State}
	if res.State != Passed {
		out.Err = res.Log
		return out
	}
	rows, err := decodeRows(rep.Rows)
	if err != nil {
		return Rows{State: Unscored, Err: err.Error()}
	}
	out.Rows = rows
	return out
}

// JSON writes the cells as SQLite gave them: encoding/json alone would refuse infinity and turn 16.0 into 16.
func (r Rows) JSON() (json.RawMessage, error) {
	rows := make([][]any, len(r.Rows))
	for i, line := range r.Rows {
		rows[i] = make([]any, len(line))
		for j, value := range line {
			if f, ok := value.(float64); ok {
				value = floatJSON(f)
			}
			rows[i][j] = value
		}
	}
	return json.Marshal(rows)
}

func decodeRows(raw [][]json.RawMessage) ([][]any, error) {
	rows := make([][]any, len(raw))
	for i, line := range raw {
		rows[i] = make([]any, len(line))
		for j, cell := range line {
			text := string(cell)
			switch {
			case text == "null":
				rows[i][j] = nil
			case text[0] == '"':
				if err := json.Unmarshal(cell, &rows[i][j]); err != nil {
					return nil, err
				}
			case strings.ContainsAny(text, ".eE"):
				f, err := strconv.ParseFloat(text, 64)
				if err != nil && !errors.Is(err, strconv.ErrRange) { // 1e999 is how the child writes infinity
					return nil, err
				}
				rows[i][j] = f
			default:
				n, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					return nil, err
				}
				rows[i][j] = n
			}
		}
	}
	return rows, nil
}

// sqlSession is the database of the request in progress in the child: the setup creates it, the query uses it.
type sqlSession struct{ conn *sqlite3.Conn }

// nofile is the file system of the databases: it opens nothing, so that no query can write a file, whatever SQLite
// decides to spill. temp_store=memory is the first barrier and this one the second.
const nofile = "omnitalon-nofile"

type noFiles struct{}

func (noFiles) Open(string, vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	return nil, 0, sqlite3.CANTOPEN
}
func (noFiles) Delete(string, bool) error                   { return sqlite3.IOERR_DELETE }
func (noFiles) Access(string, vfs.AccessFlag) (bool, error) { return false, nil }
func (noFiles) FullPathname(name string) (string, error)    { return name, nil }

func init() { vfs.Register(nofile, noFiles{}) }

func (s *sqlSession) release() {
	conn := s.conn
	s.conn = nil
	func() {
		defer func() { recover() }() // a connection broken by an out-of-memory error may not close; it is dropped
		conn.Close()
	}()
}

// panicReply: go-sqlite3 panics when SQLite has no memory left. Other panics are bugs of the sandbox.
func panicReply(r any, query bool) reply {
	if err, ok := r.(error); ok && err.Error() == "sqlite3: out of memory" {
		if query {
			return reply{State: Failed, Log: "la requête manque de mémoire : out of memory"}
		}
		return reply{State: Unscored, Log: "le script de préparation manque de mémoire : out of memory"}
	}
	return reply{State: Unscored, Log: fmt.Sprintf("erreur interne de SQLite : %v", r)}
}

// setup opens the database and runs the script, which may build the schema and the rows, nothing else.
func (s *sqlSession) setup(ctx context.Context, req request) (rep reply) {
	s.release()
	defer func() {
		if r := recover(); r != nil {
			s.release()
			rep = panicReply(r, false)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	unscored := func(format string, args ...any) reply {
		s.release()
		return reply{State: Unscored, Log: fmt.Sprintf(format, args...)}
	}

	conn, err := sqlite3.OpenFlags("file::memory:?vfs="+nofile, sqlite3.OPEN_READWRITE|sqlite3.OPEN_CREATE|sqlite3.OPEN_URI)
	if err != nil {
		return unscored("SQLite n'a pas démarré : %v", err)
	}
	s.conn = conn
	conn.SetInterrupt(ctx)
	defer func() {
		if s.conn != nil {
			s.conn.SetInterrupt(context.Background()) // the query sets its own
		}
	}()
	// Before the script, and without an authorizer: these are the limits of both the script and the query.
	conn.Limit(sqlite3.LIMIT_LENGTH, sqlMaxLength)
	conn.Limit(sqlite3.LIMIT_ATTACHED, 0)
	for _, pragma := range []string{fmt.Sprintf("PRAGMA hard_heap_limit=%d", sqlMaxHeap), "PRAGMA temp_store=memory"} {
		if err := conn.Exec(pragma); err != nil {
			return unscored("SQLite n'a pas démarré : %v", err)
		}
	}
	// Models often write strings in double quotes: stock SQLite accepts them, and so did the reference scores.
	if _, err := conn.Config(sqlite3.DBCONFIG_DQS_DML, true); err != nil {
		return unscored("SQLite n'a pas démarré : %v", err)
	}
	if stmt, _, err := conn.Prepare("PRAGMA temp_store"); err != nil || stmt == nil {
		return unscored("SQLite n'a pas démarré : %v", err)
	} else {
		memory := stmt.Step() && stmt.ColumnInt(0) == 2
		stmt.Close()
		if !memory {
			return unscored("SQLite garde ses fichiers temporaires sur le disque")
		}
	}

	conn.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, _, _, _, _ string) sqlite3.AuthorizerReturnCode {
		switch action {
		case sqlite3.AUTH_ATTACH, sqlite3.AUTH_DETACH, sqlite3.AUTH_PRAGMA:
			return sqlite3.AUTH_DENY
		}
		return sqlite3.AUTH_OK
	})
	if err := conn.Exec(req.Setup); err != nil {
		return unscored("le script de préparation a échoué : %v", err)
	}
	return reply{State: Passed}
}

// query runs the query of the model on the database that the setup made.
func (s *sqlSession) query(ctx context.Context, req request) (rep reply) {
	conn := s.conn
	if conn == nil {
		return reply{State: Unscored, Log: "pas de base préparée"}
	}
	defer s.release()
	defer func() {
		if r := recover(); r != nil {
			rep = panicReply(r, true)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	conn.SetInterrupt(ctx)

	// The query may read: an allow-list, so that what SQLite adds later is refused until someone looks at it.
	conn.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, _, name4th, _, _ string) sqlite3.AuthorizerReturnCode {
		switch action {
		case sqlite3.AUTH_SELECT, sqlite3.AUTH_READ, sqlite3.AUTH_RECURSIVE:
			return sqlite3.AUTH_OK
		case sqlite3.AUTH_FUNCTION:
			if !strings.EqualFold(name4th, "load_extension") {
				return sqlite3.AUTH_OK
			}
		}
		return sqlite3.AUTH_DENY
	})
	failed := func(err error) reply {
		if ctx.Err() != nil {
			return reply{State: TimedOut, Log: "délai dépassé"}
		}
		// A file that SQLite cannot use or a disk that is full is not a mistake of the query.
		if errors.Is(err, sqlite3.IOERR) || errors.Is(err, sqlite3.CANTOPEN) || errors.Is(err, sqlite3.FULL) {
			return reply{State: Unscored, Log: err.Error()}
		}
		return reply{State: Failed, Log: err.Error()}
	}
	refused := func(format string, args ...any) reply {
		return reply{State: Failed, Log: fmt.Sprintf(format, args...)}
	}

	if strings.IndexByte(req.Code, 0) >= 0 {
		return refused("la requête contient un octet nul")
	}
	stmt, tail, err := conn.Prepare(req.Code)
	switch {
	case err != nil:
		return failed(err)
	case stmt == nil:
		return refused("la requête est vide")
	}
	defer stmt.Close()
	if hasStatement(conn, tail) {
		return refused("une seule instruction est acceptée")
	}
	if !stmt.ReadOnly() {
		return refused("la requête ne doit pas modifier la base")
	}

	var rows [][]json.RawMessage
	size := 0
	for stmt.Step() {
		if len(rows) == sqlMaxRows {
			return refused("trop de lignes : %d au plus", sqlMaxRows)
		}
		line := make([]json.RawMessage, stmt.ColumnCount())
		for i := range line {
			var ok bool
			if line[i], ok = cell(stmt, i, &size); !ok {
				return refused("résultat trop gros : %d octets au plus", sqlMaxBytes)
			}
		}
		rows = append(rows, line)
	}
	if err := stmt.Err(); err != nil {
		return failed(err)
	}
	return reply{State: Passed, Rows: rows}
}

// hasStatement tells whether tail holds another statement: spaces, semicolons and comments do not count.
func hasStatement(conn *sqlite3.Conn, tail string) bool {
	tail = strings.TrimLeft(tail, " \t\r\n;")
	if tail == "" {
		return false
	}
	next, _, err := conn.Prepare(tail)
	if next != nil {
		next.Close()
	}
	return next != nil || err != nil // an error is text that is not a statement
}

// floatJSON keeps the point of a real, so that the reader tells 16 from 16.0, and writes infinity as 1e999.
func floatJSON(f float64) json.RawMessage {
	switch {
	case math.IsInf(f, 1):
		return json.RawMessage("1e999")
	case math.IsInf(f, -1):
		return json.RawMessage("-1e999")
	}
	text := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return json.RawMessage(text)
}

// cell writes one value as JSON. size is the total of the cells so far; a cell that would take it over the cap is not
// copied and ok is false.
func cell(stmt *sqlite3.Stmt, col int, size *int) (value json.RawMessage, ok bool) {
	switch stmt.ColumnType(col) {
	case sqlite3.INTEGER:
		value = strconv.AppendInt(nil, stmt.ColumnInt64(col), 10)
	case sqlite3.FLOAT:
		value = floatJSON(stmt.ColumnFloat(col))
	case sqlite3.TEXT:
		raw := stmt.ColumnRawText(col) // not copied: the size is checked first
		if *size+len(raw) > sqlMaxBytes {
			return nil, false
		}
		value, _ = json.Marshal(strings.ToValidUTF8(string(raw), "\uFFFD"))
	case sqlite3.BLOB:
		raw := stmt.ColumnRawBlob(col)
		if *size+2*len(raw) > sqlMaxBytes {
			return nil, false
		}
		value, _ = json.Marshal(hex.EncodeToString(raw))
	default:
		value = json.RawMessage("null")
	}
	*size += len(value)
	return value, *size <= sqlMaxBytes
}
