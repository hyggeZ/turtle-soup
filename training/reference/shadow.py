"""Bounded, offline pair scoring over stdio. The caller checks the result."""
import argparse
import hashlib
import json
import sys
from pathlib import Path

from peft import set_peft_model_state_dict
from train import (BertTokenizerFast, LoraConfig, backbone, features, get_peft_model,
                   initial_head, load_file, torch, verify)

WEIGHTS = {
    "adapter_model.safetensors": "10458b58caeb9ced7d907611be49051733dbfbb1ae0e676c985c923234bae2d6",
    "head.safetensors": "ec075c95594e07d4516ace036b1e9c33cb9622866005260b19d46581d8863d8c",
}


def score(base, adapter, rows):
    verify(base)
    for name, digest in WEIGHTS.items():
        if hashlib.sha256((adapter / name).read_bytes()).hexdigest() != digest:
            raise ValueError("unverified adapter")
    torch.set_num_threads(2)
    tokenizer = BertTokenizerFast(vocab_file=str(base / "vocab.txt"), do_lower_case=True)
    encoder = get_peft_model(backbone(base), LoraConfig(
        r=4, lora_alpha=8, target_modules=["query", "value"], lora_dropout=0., bias="none"))
    result = set_peft_model_state_dict(encoder, load_file(str(adapter / "adapter_model.safetensors")))
    if result.unexpected_keys or any("lora_" in key for key in result.missing_keys):
        raise ValueError("incomplete LoRA weights")
    encoder.eval()
    head = initial_head()
    head.load_state_dict(load_file(str(adapter / "head.safetensors")))

    def tokenize(values):
        return tokenizer(values, padding=True, truncation=True, max_length=96,
                         return_tensors="pt", return_special_tokens_mask=True)

    values = []
    with torch.inference_mode():
        for i in range(0, len(rows), 8):
            part = rows[i:i+8]
            q = tokenize([r["query"] for r in part])
            d = tokenize([r["title"] + "。" + r["surface"] for r in part])
            x = features(encoder, (q, d))
            values.extend(head(x).sigmoid().reshape(len(part), -1).diag().tolist())
    return values


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", type=Path, required=True)
    parser.add_argument("--adapter", type=Path, required=True)
    args = parser.parse_args()
    batch = json.loads(sys.stdin.buffer.read(4 << 20))
    if not 0 < len(batch) <= 500:
        raise ValueError("invalid size")
    json.dump(score(args.base, args.adapter, batch), sys.stdout, allow_nan=False)
