"""Offline two-tower relevance experiment. No DB, HTTP, or release credentials."""
import argparse
import hashlib
import json
import os
import time
from pathlib import Path

os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["TRANSFORMERS_OFFLINE"] = "1"
os.environ["TOKENIZERS_PARALLELISM"] = "false"

import torch
from torch import nn
from torch.nn import functional as F
from peft import LoraConfig, PeftModel, get_peft_model
from safetensors.torch import load_file, save_file
from transformers import BertModel, BertTokenizerFast

from dataset import dataset, pairs, train_indices
from metrics import classification, replay, threshold


REVISION = "151f4204cbb5784c4126a89a94ef0bb044273ac0"
MODEL = "uer/chinese_roberta_L-2_H-128"
FILES = {
    "config.json": "609dc78e1e2b5d4aaaaacacb7c1a18b2fe33f33abce38631ff48918e647da3d5",
    "vocab.txt": "f7863b040bae29ac474065729355252248c92d41141c1e09fbf21dd3e593a238",
    "pytorch_model.bin": "194e5adf1875070804fb6117eb52f66be1fbcfb6a0f04c885e1f85f707ea423c",
}
EPOCHS = 16
SEED = 1729


def verify(base):
    for name, digest in FILES.items():
        if hashlib.sha256((base / name).read_bytes()).hexdigest() != digest:
            raise ValueError(f"unexpected base file {name}")


def encode_set(tokenizer, part):
    def batch(texts):
        return tokenizer(texts, padding=True, truncation=True, max_length=96,
                         return_tensors="pt", return_special_tokens_mask=True)
    queries = batch([q["text"] for q in part["queries"]])
    docs = batch([d["title"] + "。" + d["surface"] for d in part["documents"]])
    return queries, docs, pairs(part)


def features(encoder, part):
    def embed(inputs):
        mask = inputs["attention_mask"].bool() & ~inputs["special_tokens_mask"].bool()
        kwargs = {k: v for k, v in inputs.items() if k != "special_tokens_mask"}
        hidden = encoder(**kwargs).last_hidden_state
        tokens = F.normalize(hidden, dim=-1)
        pooled = F.normalize((hidden * mask.unsqueeze(-1)).sum(1), dim=-1)
        return tokens, mask, pooled

    q, qm, qp = embed(part[0])
    d, dm, dp = embed(part[1])
    # Encode each short text once per step. Mean pooling captures the topic,
    # token-level maximum similarity measures matching details in both directions.
    sim = torch.einsum("qlh,dmh->qdlm", q, d)
    sim = sim.masked_fill(~(qm[:, None, :, None] & dm[None, :, None, :]), -1.0)
    q_hits = (sim.amax(3) * qm[:, None, :]).sum(-1) / qm.sum(-1, keepdim=True)
    d_hits = (sim.amax(2) * dm[None, :, :]).sum(-1) / dm.sum(-1)[None, :]
    return torch.stack((qp @ dp.T, q_hits, d_hits), dim=-1).reshape(-1, 3)


def backbone(base):
    model, loading = BertModel.from_pretrained(
        base, local_files_only=True, weights_only=True, add_pooling_layer=False,
        output_loading_info=True, attn_implementation="eager")
    if loading["missing_keys"] or loading["mismatched_keys"]:
        raise ValueError("incomplete encoder checkpoint")
    model.requires_grad_(False)
    return model.eval()


def initial_head():
    head = nn.Linear(3, 1)
    with torch.no_grad():
        head.weight.fill_(2.)
        head.bias.fill_(-3.)
    return head


def fit(base, parts, output, adapter):
    torch.manual_seed(SEED)
    encoder = backbone(base)
    head = initial_head()
    groups = [{"params": list(head.parameters()), "lr": 0.07}]
    if adapter:
        encoder = get_peft_model(encoder, LoraConfig(
            r=4, lora_alpha=8, target_modules=["query", "value"], lora_dropout=0.0, bias="none"))
        encoder.eval()  # Disable dropout, retain gradients on the low-rank factors.
        lora = [p for n, p in encoder.named_parameters() if p.requires_grad and "lora_" in n]
        if not lora or sum(p.numel() for p in lora) != sum(
                p.numel() for p in encoder.parameters() if p.requires_grad):
            raise ValueError("unexpected trainable parameters")
        groups.append({"params": lora, "lr": 0.002})

    count = sum(p.numel() for g in groups for p in g["params"])
    optimizer = torch.optim.AdamW(groups, weight_decay=0.001)
    train, valid = parts["train"], parts["validation"]
    y = torch.tensor([float(p.helpful) for p in train[2]])
    best, saved = None, None
    baseline = {k: features(encoder, parts[k]) for k in ("train", "validation")} if not adapter else {}
    for epoch in range(EPOCHS):
        optimizer.zero_grad()
        idx = train_indices(train[2], epoch)
        x = features(encoder, train) if adapter else baseline["train"]
        z = head(x).flatten()[idx]
        labels = y[idx]
        loss = F.binary_cross_entropy_with_logits(
            z, labels, pos_weight=(len(idx) - labels.sum()) / labels.sum())
        if not torch.isfinite(loss):
            raise ValueError("non-finite loss")
        loss.backward()
        optimizer.step()
        with torch.no_grad():
            x = features(encoder, valid) if adapter else baseline["validation"]
            scores = head(x).sigmoid().flatten().tolist()
            cut = threshold(valid[2], scores)
            metrics = classification(valid[2], scores, cut)
            quality = (-metrics["fp"], metrics["averagePrecision"])
            if best is None or quality > best:
                best = quality
                saved = dict(epoch=epoch+1, threshold=cut, validation=metrics,
                             trainable=count, trainLoss=loss.item())
                save_file(head.state_dict(), str(output / "head.safetensors"))
                if adapter:
                    encoder.save_pretrained(output, safe_serialization=True, save_embedding_layers=False)
                check_scores = scores

    encoder = backbone(base)
    if adapter:
        encoder = PeftModel.from_pretrained(encoder, output, is_trainable=False, local_files_only=True)
        encoder.eval()
    head.load_state_dict(load_file(str(output / "head.safetensors")))
    with torch.no_grad():
        scores = head(features(encoder, valid)).sigmoid().flatten().tolist()
        delta = max(abs(a-b) for a, b in zip(scores, check_scores))
        if delta > 1e-6:
            raise ValueError("reload mismatch")
        saved["reloadMaxError"] = delta
        test = parts["test"]
        predictions = head(features(encoder, test)).sigmoid().flatten().tolist()
        saved["test"] = classification(test[2], predictions, saved["threshold"])
        saved["replay"] = replay(test[2], predictions, saved["threshold"])
        saved["testCandidates"] = [
            dict(query=p.query_id, doc=p.doc_id, rank=p.rank, expected=p.helpful, score=v)
            for p, v in zip(test[2], predictions) if p.rank]
    return saved


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", type=Path, required=True)
    parser.add_argument("--data", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    started = time.perf_counter()
    verify(args.base)
    doc = dataset(args.data)
    torch.set_num_threads(2)
    torch.use_deterministic_algorithms(True)
    tokenizer = BertTokenizerFast(vocab_file=str(args.base/"vocab.txt"), do_lower_case=True)
    parts = {s["name"]: encode_set(tokenizer, s) for s in doc["sets"]}
    report = dict(model=MODEL, revision=REVISION, dataSha256=doc["sha256"],
                  torch=torch.__version__, epochs=EPOCHS, seed=SEED, device="cpu",
                  pairs={name: len(part[2]) for name, part in parts.items()})
    args.out.mkdir(parents=True, exist_ok=False)
    for name in ("head", "lora"):
        target = args.out / name
        target.mkdir()
        result = fit(args.base, parts, target, name == "lora")
        report[name] = result
        print(name, result["replay"], flush=True)
    report["seconds"] = round(time.perf_counter() - started, 3)
    (args.out/"report.json").write_text(json.dumps(report, indent=2, allow_nan=False)+"\n", encoding="utf-8")


if __name__ == "__main__":
    main()
