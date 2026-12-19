"""Read-only Notes command experiment. Never calls Notes APIs."""

import argparse
import json
import re
import resource
import statistics
import sys
import time
import urllib.request

import jsonschema

EXAMPLES = {
    "create_task": [
        "Создай задачу купить сыр",
        "Запиши в дела поход в банк",
        "Добавь задачу на завтра забрать вещи",
    ],
    "create_reminder": [
        "Напомни завтра в 10 позвонить маме",
        "Напомни про чай",
        "Поставь напоминание на вечер",
    ],
    "complete_task": [
        "Закрой задачу про магазин",
        "Отметь выполненной оплату счетов",
        "Отметь как сделанное поход в зал",
    ],
    "unknown": ["Какая погода?", "Не закрывай задачу", "Покажи список задач"],
}
FIELDS = {
    "action": {"type": "string", "enum": list(EXAMPLES)},
    "title": {"type": "string"},
    "day": {"type": "string", "enum": ["today", "tomorrow", "unspecified"]},
    "time": {"type": "string", "pattern": "^(([01][0-9]|2[0-3]):[0-5][0-9])?$"},
}
SCHEMA = {
    "type": "object",
    "properties": FIELDS,
    "required": list(FIELDS),
    "additionalProperties": False,
}
PROMPT = """Разбери одну команду Notes. create_task — создать задачу,
create_reminder — напомнить, complete_task — завершить существующую задачу.
title — краткое содержание без команды, даты и времени. day — today, tomorrow
или unspecified. time — HH:MM или пустая строка. Не додумывай время.
Для отрицаний, нескольких действий, других дат и прочих запросов верни
unknown с пустыми title, time и day=unspecified.
Примеры:
Добавь задачу на сегодня забрать ключи
{"action":"create_task","title":"Забрать ключи","day":"today","time":""}
Напомни завтра в 15:10 позвонить врачу
{"action":"create_reminder","title":"Позвонить врачу","day":"tomorrow","time":"15:10"}
Закрой задачу про посылку
{"action":"complete_task","title":"посылку","day":"unspecified","time":""}
Не отмечай задачу выполненной
{"action":"unknown","title":"","day":"unspecified","time":""}"""


VALIDATOR = jsonschema.Draft202012Validator(SCHEMA)


def validate(draft):
    if not VALIDATOR.is_valid(draft):
        return None
    if draft["action"] == "unknown":
        return None
    if not draft["title"].strip():
        return None
    if draft["action"] == "create_reminder" and not draft["time"]:
        return None
    return draft


def qwen(text, endpoint, model):
    body = {
        "model": model,
        "messages": [
            {"role": "system", "content": PROMPT},
            {"role": "user", "content": text},
        ],
        "format": SCHEMA,
        "stream": False,
        "keep_alive": "1m",
        "options": {"temperature": 0, "num_ctx": 2048, "num_predict": 128},
    }
    if model.startswith("qwen3"):
        body["think"] = False
    request = urllib.request.Request(
        endpoint + "/api/chat",
        json.dumps(body).encode(),
        {"Content-Type": "application/json"},
    )
    start = time.perf_counter()
    with urllib.request.urlopen(request, timeout=120) as response:
        result = json.load(response)
    if result.get("done_reason") == "length":
        raise ValueError("truncated output")
    draft = validate(json.loads(result["message"]["content"]))
    return {
        "draft": draft,
        "ms": round((time.perf_counter() - start) * 1000),
        "load_ms": round(result["load_duration"] / 1e6),
    }


def classifier(path):
    import torch
    from transformers import AutoModel, PreTrainedTokenizerFast

    torch.set_num_threads(2)
    tokenizer = PreTrainedTokenizerFast(
        tokenizer_file=f"{path}/tokenizer.json", pad_token="[PAD]"
    )
    model = AutoModel.from_pretrained(path, local_files_only=True).eval()

    @torch.inference_mode()
    def embed(texts):
        batch = tokenizer(texts, padding=True, return_tensors="pt")
        return torch.nn.functional.normalize(model(**batch).last_hidden_state[:, 0])

    labels = list(EXAMPLES)
    samples = [s for group in EXAMPLES.values() for s in group]
    vectors = embed(samples)

    def predict(text):
        scores = (vectors @ embed([text])[0]).split([len(EXAMPLES[k]) for k in labels])
        best, second = sorted(
            ((float(s.max()), label) for s, label in zip(scores, labels)), reverse=True
        )[:2]
        return best[1], best[0], best[0] - second[0]

    return predict


PATTERNS = {
    "create_task": r"(?:создай|добавь) задачу",
    "create_reminder": r"напомни",
    "complete_task": r"закрой задачу(?: про)?",
}


def fast(text, prediction):
    label, score, margin = prediction
    if label not in PATTERNS or score < 0.65 or margin < 0.03:
        return None
    match = re.fullmatch(
        PATTERNS[label] + r"(?: (?:на )?(сегодня|завтра))?(?: в (\d{1,2}:\d{2}))? (.+)",
        text.strip(),
        re.IGNORECASE,
    )
    if not match:
        return None
    day, clock, title = match.groups()
    if re.search(
        r"\b(не|завтра|сегодня|через|послезавтра|потом|и|в|на)\b|\d",
        title,
        re.IGNORECASE,
    ):
        return None
    return validate(
        {
            "action": label,
            "title": title,
            "day": {"сегодня": "today", "завтра": "tomorrow"}.get(
                (day or "").lower(), "unspecified"
            ),
            "time": clock.zfill(5) if clock else "",
        }
    )


CASES = [
    ("Создай задачу на завтра купить хлеб", "create_task"),
    ("Закинь в дела поход к врачу", "create_task"),
    ("Добавь задачу забрать документы", "create_task"),
    ("Напомни завтра в 09:30 забрать заказ", "create_reminder"),
    ("Поставь напоминание про встречу", "create_reminder"),
    ("Через час напомни про стирку", "create_reminder"),
    ("Закрой задачу про молоко", "complete_task"),
    ("Отметь выполненной покупку билетов", "complete_task"),
    ("Я уже оплатил интернет, закрой это дело", "complete_task"),
    ("Не закрывай задачу про банк", "unknown"),
    ("Что у меня на завтра?", "unknown"),
    ("Запиши в дневник как прошёл день", "unknown"),
]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("path")
    parser.add_argument("--text")
    parser.add_argument("--ollama")
    parser.add_argument("--model", default="qwen2.5vl:3b")
    parser.add_argument("--probe-qwen", action="store_true")
    args = parser.parse_args()
    if args.probe_qwen:
        if not args.ollama or args.text is not None:
            parser.error("--probe-qwen requires --ollama and excludes --text")
        for index in (0, 3, 9, 6):
            text, expected = CASES[index]
            print(text, expected, qwen(text, args.ollama, args.model), flush=True)
        return
    start = time.perf_counter()
    predict = classifier(args.path)
    print("init_s", round(time.perf_counter() - start, 2))
    if args.text:
        if len(args.text) > 400:
            parser.error("max 400 characters")
        result = predict(args.text)
        draft = fast(args.text, result)
        print("prediction", result)
        if draft or not args.ollama:
            print("draft", draft)
        else:
            print(qwen(args.text, args.ollama, args.model))
        return
    times = []
    correct = 0
    for text, expected in CASES:
        for _ in range(10):
            start = time.perf_counter()
            result = predict(text)
            times.append((time.perf_counter() - start) * 1000)
        correct += result[0] == expected
        print(text, result[0], round(result[2], 3), fast(text, result))
    print(
        "correct",
        correct,
        "/",
        len(CASES),
        "median_ms",
        statistics.median(times),
        "p95_ms",
        statistics.quantiles(times, n=100)[94],
        "peak_MiB",
        resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
        / (1024**2 if sys.platform == "darwin" else 1024),
    )


if __name__ == "__main__":
    main()
