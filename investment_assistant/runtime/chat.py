"""The chat turns (spec §9.1): every turn rewrites the chat's MCP config for the latest ok run's
trading session, runs one runtime turn under the shared lock and persists the user and assistant
message rows. The page service (Task 5) streams these events; ``Busy`` maps to 409 there."""

from __future__ import annotations

import threading
import uuid
from collections.abc import Iterator
from datetime import datetime

import investment_assistant.core.market as market
from investment_assistant.runtime import lock, mcpconfig
from investment_assistant.runtime.base import (
    REPO_ROOT,
    TERMINAL_KINDS,
    Runtime,
    RuntimeEvent,
    RuntimeSpec,
    market_supplement,
    workspace_file,
)

# 每个对话一个取消事件：cancel(chat_id) 置位，turn 开头清零。
_cancels: dict[str, threading.Event] = {}


def start_chat(conn, *, spec: RuntimeSpec) -> dict:
    """A new chat row carrying the runtime/provider/model it was opened with (v3 设计验收 17)."""
    from investment_assistant.facts import plan_repo

    return plan_repo.insert_chat(
        conn,
        {
            "chat_id": uuid.uuid4().hex,
            "runtime": spec.runtime,
            "provider": spec.provider,
            "model": spec.model,
        },
    )


def first_turn_prompt(text: str) -> str:
    """首轮提示词（spec §9.5）：操作手册正文接在用户问题前；非美股的市场补充紧跟在手册之后。"""
    playbook = workspace_file("playbook.md").read_text(encoding="utf-8").strip()
    supplement = market_supplement()
    if supplement:
        playbook = f"{playbook}\n\n{supplement}"
    return playbook + "\n\n" + text


def cancel(chat_id: str) -> None:
    """Ask the running turn of this chat to stop; the next turn clears the flag itself."""
    _cancels.setdefault(chat_id, threading.Event()).set()


def turn(
    *,
    chat_id: str,
    text: str,
    cfg,
    runtime: Runtime,
    now: datetime,
) -> Iterator[RuntimeEvent]:
    """One user turn: stream the runtime events, then write the assistant row with the terminal
    status (ok | error | cancelled | timeout), the session it read, the usage and the tool refs."""
    import investment_assistant.core.tx as core_tx
    from investment_assistant.facts import plan_repo
    from investment_assistant.facts import repo as facts_repo

    del now  # 消息行的时间戳由数据库缺省；参数保留给调用方对齐
    with core_tx.read_only_tx() as conn:
        chat_row = plan_repo.chat(conn, chat_id)
        if chat_row is None:
            raise ValueError("no_chat")
        if chat_row["read_only"]:
            raise ValueError("chat_read_only")
        latest = facts_repo.latest_ok_run(conn)
        if latest is None:
            raise ValueError("no_run")
        session = latest["session"]
        seq = plan_repo.next_message_seq(conn, chat_id)
    agent_session = f"chat-{chat_id}-{seq}"
    workdir = lock.market_base(cfg) / "chats" / chat_id
    mcpconfig.write(workdir, repo_root=REPO_ROOT, session=session, mode="chat", agent_session=agent_session,
                    market=market.current().code)
    prompt = text
    if seq == 1:  # 首轮把操作手册正文接在提示词前（spec §9.5）
        prompt = first_turn_prompt(text)
    spec = RuntimeSpec(runtime=chat_row["runtime"], provider=chat_row["provider"], model=chat_row["model"])
    cancel_event = _cancels.setdefault(chat_id, threading.Event())
    cancel_event.clear()
    parts: list[str] = []
    tool_refs: list[str] = []
    usage = {"input": 0, "output": 0, "total": 0}
    terminal = RuntimeEvent("error", text="runtime_ended_without_terminal")
    try:
        with lock.acquire("chat", cfg=cfg):
            # 用户行在拿到锁之后才写：Busy 竞态下不留「有问无答」的孤儿消息行（终审 M3）
            with core_tx._tx() as conn:
                plan_repo.insert_message(
                    conn,
                    {
                        "chat_id": chat_id,
                        "seq": seq,
                        "role": "user",
                        "content": text,
                        "session": session,
                        "status": "ok",
                    },
                )
                if seq == 1:
                    plan_repo.update_chat(conn, chat_id, title=_title_of(text))
                plan_repo.touch_chat(conn, chat_id)
            yield RuntimeEvent("start", text=agent_session)
            for event in runtime.run(
                prompt=prompt,
                workdir=workdir,
                session_id=f"chat-{chat_id}",  # 同一对话续接同一 Pi 会话（spec §9.1）
                timeout_seconds=cfg.v3.chat_turn_seconds,
                cancel=cancel_event,
                spec=spec,
                env_extra={},
            ):
                if event.kind == "text":
                    parts.append(event.text)
                elif event.kind == "tool_end" and event.ref:
                    tool_refs.append(event.ref)
                elif event.kind == "usage" and event.usage:
                    for key in usage:
                        usage[key] += int(event.usage.get(key, 0) or 0)
                if event.kind in TERMINAL_KINDS:
                    terminal = event
                yield event
        status, error = _status_of(terminal)
        with core_tx._tx() as conn:
            plan_repo.insert_message(
                conn,
                {
                    "chat_id": chat_id,
                    "seq": plan_repo.next_message_seq(conn, chat_id),
                    "role": "assistant",
                    "content": "".join(parts),
                    "session": session,
                    "agent_session": agent_session,
                    "status": status,
                    "error": error,
                    "usage": usage,
                    "tool_refs": tool_refs,
                },
            )
            plan_repo.touch_chat(conn, chat_id)
    finally:
        # 轮次结束即移除该对话的取消事件（含消费方提前关流）：长驻页面服务不因每个对话漏
        # 一个 Event（修复轮 Minor 4）；之后的 cancel 会重建一个，由下一轮清零。
        _cancels.pop(chat_id, None)


def _title_of(text: str) -> str:
    text = text.strip()
    return text[:30] + ("…" if len(text) > 30 else "")


def _status_of(terminal: RuntimeEvent) -> tuple[str, str | None]:
    """结束事件 -> (消息行状态, 原因)；error('timeout') 记为 timeout。"""
    if terminal.kind == "done":
        return "ok", None
    if terminal.kind == "cancelled":
        return "cancelled", None
    if terminal.text == "timeout":
        return "timeout", "timeout"
    return "error", terminal.text or "error"
