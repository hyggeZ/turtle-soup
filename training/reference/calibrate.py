"""Use saved heads, calibrate on non-first hits and evaluate the frozen audit set."""
import argparse
import json
from pathlib import Path

from train import (MODEL, REVISION, BertTokenizerFast, PeftModel, backbone, encode_set,
                   features, initial_head, load_file, torch, verify)
from dataset import dataset
from metrics import calibrate, rank_scores, replay


def evaluate(encoder, head, parts):
    def predict(part):
        with torch.no_grad():
            return head(features(encoder, part)).sigmoid().flatten().tolist()

    valid, regression, audit = parts
    policy = calibrate(valid[2], predict(valid))
    out = dict(policy, testCandidates=[])
    for name, part in (("regression", regression), ("replay", audit)):
        rows = part[2]
        values = predict(part)
        scores = rank_scores(rows, values, policy["mode"])
        out[name] = replay(rows, scores, policy["threshold"])
        if name == "replay":
            for p, score, v in zip(rows, scores, values):
                if p.rank:
                    out["testCandidates"].append(dict(
                        query=p.query_id, doc=p.doc_id, rank=p.rank, expected=p.helpful,
                        probability=v, score=score))
    return out


def main():
    parser = argparse.ArgumentParser()
    for name in ("base", "trained", "original", "audit", "out"):
        parser.add_argument("--" + name, type=Path, required=True)
    args = parser.parse_args()
    verify(args.base)
    original = dataset(args.original)
    audit = dataset(args.audit)
    source = json.loads((args.trained / "report.json").read_text(encoding="utf-8"))
    if (source["dataSha256"] != original["sha256"] or
            source["revision"] != REVISION or audit["sets"][0] != original["sets"][0]):
        raise ValueError("training provenance mismatch")
    previous = {d["surface"] for s in original["sets"] for d in s["documents"]}
    if previous.intersection(d["surface"] for d in audit["sets"][2]["documents"]):
        raise ValueError("audit corpus overlaps an older split")
    torch.set_num_threads(2)
    torch.use_deterministic_algorithms(True)
    tokenizer = BertTokenizerFast(vocab_file=str(args.base/"vocab.txt"), do_lower_case=True)
    parts = [encode_set(tokenizer, part) for part in
             (audit["sets"][1], original["sets"][2], audit["sets"][2])]
    report = dict(model=MODEL, revision=REVISION, dataSha256=audit["sha256"],
                  trainedOn=original["sha256"])
    for name in ("head", "lora"):
        folder = args.trained / name
        encoder = backbone(args.base)
        if name == "lora":
            encoder = PeftModel.from_pretrained(encoder, folder, is_trainable=False,
                                                local_files_only=True)
            encoder.eval()
        head = initial_head()
        head.load_state_dict(load_file(str(folder / "head.safetensors")))
        report[name] = evaluate(encoder, head, parts)
        print(name, {k: v for k, v in report[name].items() if k != "testCandidates"})
    with args.out.open("x", encoding="utf-8") as f:
        json.dump(report, f, indent=2, allow_nan=False)
        f.write("\n")


if __name__ == "__main__":
    main()
