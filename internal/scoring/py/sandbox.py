"""What scoring.py expects of Ignis's sandbox. FENCE and extract_code are the original ones; the code and the queries do
not run here: the caller runs them in the sandbox of Omnitalon, then scores the same answer again with the results."""

from __future__ import annotations

import re

FENCE = re.compile(r"```[ \t]*([\w+-]*)[^\n]*\n(.*?)```", re.S)


def extract_code(text: str, lang: str = "python") -> str:
    """Last fenced block in the wanted language, else last fenced block, else the raw text."""
    blocks = FENCE.findall(text or "")
    if not blocks:
        # an unterminated fence (cut-off answer) still counts if the code is complete
        m = re.search(r"```[ \t]*[\w+-]*[^\n]*\n(.*)$", text or "", re.S)
        return m.group(1) if m else (text or "")
    same = [b for l, b in blocks if l.lower() in (lang, {"python": "py", "sql": "sqlite"}.get(lang, lang))]
    pool = same or [b for _, b in blocks]
    if lang == "python":  # prefer the block that defines things over a usage example
        defs = [b for b in pool if re.search(r"^\s*(def|class|import|from)\s", b, re.M)]
        pool = defs or pool
        return max(pool, key=len) if len(pool) > 1 and not same else pool[-1]
    return pool[-1]


class NeedRun(Exception):
    """The score depends on a run that has not been made yet."""

    def __init__(self, kind: str, **args):
        super().__init__(kind)
        self.request = {"kind": kind, **args}


# Results of the runs already made for the answer being scored, in the order in which they are asked.
results: list[dict] = []


def _result(kind: str, **args) -> dict:
    if not results:
        raise NeedRun(kind, **args)
    return results.pop(0)


def run_python_tests(code: str, tests: str, timeout: float = 20) -> tuple[bool, str]:
    r = _result("python", code=code, tests=tests, timeout=timeout)
    return r["passed"], r["log"][-1500:]


def run_sql(setup: str, query: str, timeout: float = 10) -> tuple[list | None, str]:
    r = _result("sql", setup=setup, code=query, timeout=timeout)
    if not r["passed"]:
        return None, r["log"]
    return [tuple(row) for row in r["rows"]], ""
