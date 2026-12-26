"""Threshold selection sees validation only. Replay never changes the first hit."""
import math


def check(rows, scores):
    if len(rows) != len(scores) or not all(math.isfinite(v) and 0 <= v <= 1 for v in scores):
        raise ValueError("incomplete or invalid model scores")


def threshold(rows, scores):
    check(rows, scores)
    return min(v for p, v in zip(rows, scores) if p.helpful)


def classification(rows, scores, cutoff):
    check(rows, scores)
    tp = fp = fn = tn = 0
    buckets = {}
    for p, v in zip(rows, scores):
        if p.helpful:
            if v >= cutoff:
                tp += 1
            else:
                fn += 1
        elif v >= cutoff:
            fp += 1
        else:
            tn += 1
        bucket = buckets.setdefault(v, [0, 0])
        bucket[0] += int(p.helpful)
        bucket[1] += 1
    # Tied scores share a precision value, independent of corpus order.
    hits = counted = ap = 0
    for v in sorted(buckets, reverse=True):
        positive, size = buckets[v]
        hits += positive
        counted += size
        ap += positive * hits / counted
    return dict(tp=tp, fp=fp, fn=fn, tn=tn, precision=tp/max(tp+fp, 1),
                recall=tp/max(tp+fn, 1), averagePrecision=ap/max(tp+fn, 1))


def replay(rows, scores, cutoff):
    check(rows, scores)
    kept, errors, extra, secondary, lost = 0, 0, 0, 0, []
    for p, v in zip(rows, scores):
        if not p.rank:
            continue
        secondary += int(p.rank > 1 and p.helpful)
        extra += int(not p.helpful)
        if p.rank == 1 or v >= cutoff:
            kept += 1
            errors += int(not p.helpful)
        elif p.helpful:
            lost.append([p.query_id, p.doc_id])
    return dict(before=sum(p.rank > 0 for p in rows), kept=kept, errorsBefore=extra,
                errorsAfter=errors, secondaryPositive=secondary, lost=lost,
                eligibleForShadow=bool(secondary and not lost and errors < extra))
