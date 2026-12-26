"""Frozen public fixtures, completely independent of the application database."""
import hashlib
import json
from dataclasses import dataclass


@dataclass(frozen=True)
class Pair:
    query_id: str
    doc_id: int
    helpful: bool
    rank: int
    overlap: float


def dataset(path):
    doc = json.loads(path.read_text(encoding="utf-8-sig"))
    if doc["schema"] != "synthetic-reference-v1" or doc["embedding"] != "text-embedding-v4":
        raise ValueError("expected the Go synthetic learning-data export")
    sets = doc["sets"]
    packed = json.dumps(sets, ensure_ascii=False, separators=(",", ":")).encode()
    if hashlib.sha256(packed).hexdigest() != doc["sha256"]:
        raise ValueError("fixture digest mismatch")
    if [s["name"] for s in sets] != ["train", "validation", "test"]:
        raise ValueError("invalid split")
    texts, surfaces, ids = set(), set(), set()
    for split in sets:
        local = set()
        for d in split["documents"]:
            if d["id"] in ids or d["surface"] in surfaces:
                raise ValueError("story leakage")
            local.add(d["id"])
            ids.add(d["id"])
            surfaces.add(d["surface"])
        for q in split["queries"]:
            if q["text"] in texts or not q["text"]:
                raise ValueError("query leakage")
            texts.add(q["text"])
            for k in ("expected", "retrieved"):
                if len(q[k]) != len(set(q[k])) or not set(q[k]) <= local:
                    raise ValueError("duplicate or foreign document")
    return doc


def pairs(split):
    result = []
    for q in split["queries"]:
        order = {key: pos for pos, key in enumerate(q["retrieved"], 1)}
        chars = set(q["text"])
        for d in split["documents"]:
            coverage = len(chars & set(d["title"] + d["surface"])) / len(chars)
            result.append(Pair(q["id"], d["id"], d["id"] in q["expected"],
                               order.get(d["id"], 0), coverage))
    return result


def train_indices(rows, epoch):
    by_query = {}
    selected = []
    for i, p in enumerate(rows):
        if p.helpful:
            selected.append(i)
        else:
            by_query.setdefault(p.query_id, []).append(i)
    for indices in by_query.values():
        indices.sort(key=lambda i: (rows[i].rank > 0, rows[i].overlap), reverse=True)
        selected.append(indices[0])
        if len(indices) > 1:
            selected.append(indices[1 + epoch % (len(indices) - 1)])
    return selected
