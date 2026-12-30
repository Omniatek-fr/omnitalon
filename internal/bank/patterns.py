"""Try patterns with the engine of the scorers: a list of {"pattern", "flags"} on stdin, a fault or "" for each on stdout."""

import json
import re
import sys


def fault(entry):
    flags = re.I
    for letter in entry["flags"]:
        flags |= {"s": re.S, "m": re.M}[letter]
    try:
        found = re.search(entry["pattern"], "", flags)
    except Exception as error:
        return f"{type(error).__name__}: {error}"
    return "it accepts an empty text" if found else ""


json.dump([fault(entry) for entry in json.load(sys.stdin.buffer)], sys.stdout)
