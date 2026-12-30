"""Run an answer, then its tests, and give the verdict to the host.

Stdin holds a line "marker size", then the answer (size bytes), then the tests. The verdict is the last line of the
output, "marker passed" or "marker unscored"; without it, the answer failed. This file has its own globals and its own
copy of the builtins: an answer may name a function `compile` or `str`.
"""

import os
import sys
import time

LIBRARY = "/lib/python3.14"


def sandbox_lacks(error):
    """Tell whether the answer needs something that Python has on a PC and not here. Only the final exception counts."""
    kind = type(error)
    if kind is RuntimeError:
        return error.args == ("can't start new thread",)
    if kind is ModuleNotFoundError:
        shipped = {name.removesuffix(".pyc") for name in os.listdir(LIBRARY)}.union(sys.builtin_module_names)
        return error.name in sys.stdlib_module_names and error.name not in shipped
    if kind is OSError:  # a socket opened by the answer itself is another matter
        return raised_in(error, "asyncio/selector_events.py", "_make_self_pipe")
    if kind is FileNotFoundError:
        return raised_in(error, "tempfile.py", "_get_default_tempdir")
    return (kind.__module__, kind.__qualname__) == ("zoneinfo._common", "ZoneInfoNotFoundError")


def raised_in(error, file, function):
    step = error.__traceback__
    while step is not None:
        code = step.tb_frame.f_code
        if (code.co_filename, code.co_name) == (f"{LIBRARY}/{file}", function):
            return True
        step = step.tb_next
    return False


def main():
    # The answer can replace any of these: keep the real ones.
    write, leave, show = os.write, os._exit, sys.__excepthook__
    marker, size = sys.stdin.buffer.readline().split()
    passed, unscored = b"\n%s passed\n" % marker, b"\n%s unscored\n" % marker
    answer = sys.stdin.buffer.read(int(size)).decode()
    tests = sys.stdin.buffer.read().decode()
    names = sys.modules["__main__"].__dict__
    time.sleep = lambda seconds: None  # waiting proves nothing about an answer

    verdict = passed
    try:
        # Two programs: an answer that ends with an open block or a backslash does not swallow its tests.
        answer = compile(answer, "main.py", "exec", dont_inherit=True)
        tests = compile(tests, "tests.py", "exec", dont_inherit=True)
        exec(answer, names)
        exec(tests, names)
    except BaseException as error:
        verdict = b""
        try:
            error.__traceback__ = error.__traceback__.tb_next  # without this file
            show(type(error), error, error.__traceback__)
            if sandbox_lacks(error):
                verdict = unscored
        except BaseException:
            pass
    for stream in (sys.stdout, sys.stderr, sys.__stdout__, sys.__stderr__):
        try:
            stream.flush()
        except BaseException:
            pass  # closed, detached or replaced by the answer
    # Straight to the host, then out: nothing that the answer left behind can run or print after the verdict.
    try:
        write(1, verdict)
    except OSError:
        write(2, verdict)
    leave(0)


main()
