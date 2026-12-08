#!/usr/bin/env python3
"""Конвертирует лог сессии Claude Code (*.jsonl) в читаемую историю Markdown.

Оставляет сообщения пользователя и ответы модели; вызовы инструментов
сворачивает в одну строку (какой инструмент и что делал). Скрытые
рассуждения, служебные записи и результаты инструментов не включаются.
Личные данные (домашний путь, имя пользователя, e-mail) заменяются.

Использование:
    python3 scripts/export_ai_history.py ~/.claude/projects/<проект>/<сессия>.jsonl docs/AI_HISTORY.md
"""
import json
import re
import sys
from pathlib import Path

EMAIL = re.compile(r"[\w.+-]+@[\w-]+\.[\w.]+")
REMINDER = re.compile(r"<system-reminder>.*?</system-reminder>", re.S)
PASTE_TAG = re.compile(r"</?pasted_content[^>]*>")


def sanitize(text: str) -> str:
    home = str(Path.home())
    user = Path.home().name
    text = text.replace(home, "~")
    text = re.sub(r"/private/tmp/claude-\d+/s/\w+/scratchpad", "<scratchpad>", text)
    text = EMAIL.sub("<email>", text)
    text = re.sub(rf"\b{re.escape(user)}\b", "<user>", text)
    return text


def tool_line(block: dict) -> str:
    name = block.get("name", "tool")
    inp = block.get("input") or {}
    what = inp.get("description") or inp.get("file_path") or inp.get("path") or ""
    if not what and "command" in inp:
        what = inp["command"].strip().splitlines()[0][:120]
    if not what and "query" in inp:
        what = inp["query"]
    return f"> 🔧 `{name}` — {what}".rstrip(" —")


def main(src: str, dst: str) -> None:
    out = ["# История работы с AI (Claude Code)", "",
           "Автоматически выгружено из лога сессии скриптом `scripts/export_ai_history.py`.",
           "Включены сообщения пользователя и ответы модели; вызовы инструментов показаны одной строкой",
           "(сам код — в репозитории). Скрытые рассуждения модели и вывод команд не включены.",
           "Личные данные (путь домашней папки, имя пользователя, e-mail) заменены.", ""]
    last_role = None
    for line in open(src, encoding="utf-8"):
        rec = json.loads(line)
        if rec.get("type") not in ("user", "assistant") or rec.get("isSidechain"):
            continue
        msg = rec.get("message") or {}
        content = msg.get("content")
        if isinstance(content, str):
            content = [{"type": "text", "text": content}]
        if not isinstance(content, list):
            continue
        for block in content:
            t = block.get("type")
            if rec["type"] == "user" and t == "text":
                text = PASTE_TAG.sub("", REMINDER.sub("", block.get("text", ""))).strip()
                if not text or text.startswith("<") or text.startswith("[Image:"):
                    continue
                out += ["", "---", "", "## 👤 Пользователь", "", sanitize(text), ""]
                last_role = "user"
            elif rec["type"] == "assistant" and t == "text":
                text = block.get("text", "").strip()
                if not text:
                    continue
                if last_role != "assistant":
                    out += ["### 🤖 Claude", ""]
                out += [sanitize(text), ""]
                last_role = "assistant"
            elif rec["type"] == "assistant" and t == "tool_use":
                if last_role != "assistant":
                    out += ["### 🤖 Claude", ""]
                out += [sanitize(tool_line(block)), ""]
                last_role = "assistant"
    Path(dst).parent.mkdir(parents=True, exist_ok=True)
    Path(dst).write_text("\n".join(out), encoding="utf-8")
    print(f"written {dst}")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
