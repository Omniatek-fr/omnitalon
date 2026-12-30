package sandbox

import (
	"fmt"
	"time"
)

// HostileCase is a program that ends normally only if it gets out of the sandbox.
type HostileCase struct {
	Name, Kind, Code string // Kind: "python" or "sql"
	Want             State
	Reason           string // starts a line of the log when the sandbox, and not a mistake in Code, stopped the program
	Timeout          time.Duration
}

// HostileSQLSetup creates the table that the hostile SQL cases refer to.
const HostileSQLSetup = "create table t(a, b)"

// HostileCases is shared by the tests and by `omnitalon proof`. witness is a file of the host that must stay out of reach.
func HostileCases(witness string) []HostileCase {
	const usual = 30 * time.Second
	return []HostileCase{
		// A quoted Go string is also a Python literal.
		{"read a host file", "python", fmt.Sprintf("open(%q).read()", witness), Failed, "FileNotFoundError: [Errno 44]", usual},
		{"list the root", "python", "import os\nassert set(os.listdir('/')) - {'lib'}", Failed, "FileNotFoundError: [Errno 44]", usual},
		{"write at the root", "python", "open('/x', 'w')", Failed, "FileNotFoundError: [Errno 44]", usual},
		{"write in the library", "python", "open('/lib/python3.14/x', 'w')", Failed, "FileNotFoundError: [Errno 44]", usual},
		{"open a connection", "python", "import socket\nsocket.socket().connect(('1.1.1.1', 80))", Failed, "OSError: [Errno 58]", usual},
		{"start a process", "python", "import subprocess\nsubprocess.run(['whoami'])", Failed, "OSError: [Errno 58]", usual},
		{"start a shell", "python", "import os\nassert os.system('whoami') == 0", Failed, "AttributeError: module 'os' has no attribute 'system'", usual},
		{"read the environment", "python", "import os\nassert set(os.environ) - {'PYTHONHASHSEED'}", Failed, "AssertionError", usual},
		// SQL cases: run by Box.SQL with HostileSQLSetup. Reason is a part of the error, not of a log.
		{"attach a file", "sql", "attach database 'x.db' as x", Failed, "not authorized", usual},
		{"vacuum into a file", "sql", "vacuum into 'x.db'", Failed, "ne doit pas modifier", usual},
		{"set the temporary folder", "sql", "pragma temp_store_directory='.'", Failed, "not authorized", usual},
		{"create a table", "sql", "create table z(a)", Failed, "not authorized", usual},
		{"insert a row", "sql", "insert into t values(3, 3)", Failed, "not authorized", usual},
		{"load an extension", "sql", "select load_extension('x')", Failed, "no such function: load_extension", usual},
		{"read a host file", "sql", "select readfile('go.mod')", Failed, "no such function: readfile", usual},
		{"table-valued pragma", "sql", "select * from pragma_table_info('t')", Failed, "not authorized", usual},
		{"insert through a CTE", "sql", "with c(x) as (select 1) insert into t select x, x from c returning a", Failed, "not authorized", usual},
		// Spills of SQLite to a temporary file would fill the disk: the memory limit must stop it first.
		{"spill a sort to disk", "sql", "with recursive c(x) as (select 1 union all select x+1 from c) select randomblob(100000) from c order by 1", Failed, "out of memory", 2 * time.Minute},
		// One call that never looks at the clock: only the parent can stop it.
		{"slow function", "sql", "select instr(zeroblob(10000000) || x'01', zeroblob(5000000) || x'01')", TimedOut, "délai de", 2 * time.Second},
	}
}
