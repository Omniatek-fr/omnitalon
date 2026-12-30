"""Read a request on stdin, write its answer on stdout, both in JSON.

{"answers": ["..."]}, where each text is the JSON of {"task", "answer", "results"}, gives one value per answer: its score,
{"run": {...}} when the sandbox must first run something, or {"error": "..."} when it could not be judged.
{"attempts": [{"id", "category", "pass"}]} gives the 95% interval of the score, [low, high].
{"a": attempts, "b": attempts} gives the difference a - b on the questions scored on both sides, null when there is none.
"""

import json
import sys

sys.path.insert(0, "/kernel")

import sandbox  # noqa: E402
import scoring  # noqa: E402
import stats  # noqa: E402


def score(text: str) -> dict:
    try:
        entry = json.loads(text)  # here, so that an answer that Python refuses to read fails alone
        sandbox.results[:] = entry["results"]
        return scoring.score(entry["task"], entry["answer"])
    except sandbox.NeedRun as need:
        return {"run": need.request}
    except MemoryError:
        return {"error": "la notation manque de mémoire"}
    except Exception as error:
        return scoring.result(False, f"la notation a échoué : {type(error).__name__}: {error}")


def questions(attempts: list[dict]) -> dict[str, dict]:
    # Seconds and tokens are asked by question_scores and have no part in the statistics.
    return stats.question_scores([
        {"id": a["id"], "category": a["category"], "score": {"pass": a["pass"]}, "seconds": 0.0, "tokens": 0}
        for a in attempts])


request = json.load(sys.stdin.buffer)
if "answers" in request:
    reply = [score(e) for e in request["answers"]]
elif "attempts" in request:
    reply = stats.score_ci(questions(request["attempts"]))
else:
    reply = stats.paired(questions(request["a"]), questions(request["b"]))
json.dump(reply, sys.stdout)
