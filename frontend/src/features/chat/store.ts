// The conversations of this visit: the turn being answered, what the composer holds, and the notices. It lives above
// the pages, so an answer keeps arriving while another page is on screen.
import type { QueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { errorText } from '@/api/errors'
import { cancelTurn, createChat, sendMessage } from '@/api/mutations'
import { chatQuery, toolCallQuery, type ChatDetail } from '@/api/queries'
import { readEvents } from '@/api/sse'
import type { ChatsData } from '@/api/types'
import { hrefOf } from '@/lib/router'
import { formatPrefix, type ContextChip } from './context'
import { isMutatingTool, TOOL_INVALIDATES, writeStatus } from './invalidations'

export type ToolBlock = {
  kind: 'tool'
  id: number
  tool: string
  ref: string | null
  state: 'calling' | 'ready' | 'untraceable' | 'error'
  error?: string
}
export type Block = { kind: 'text'; text: string } | ToolBlock
export type Turn = { text: string; blocks: Block[]; finished: 'running' | 'done' | 'error' | 'cancelled'; agentSession: string | null }
export type Item = { key: string; role: 'user'; text: string } | { key: string; role: 'assistant'; turn: Turn; history: boolean }
export type Conversation = {
  /** The last stored message when this visit's first turn began; what is stored after it is in `items`. */
  after: number | null
  items: Item[]
  notice: string
  error: string
  feedback: string[]
}
export type ChatState = {
  conversations: Record<string, Conversation>
  input: string
  chips: ContextChip[]
  focusPending: boolean
  activeChatId: string | null
  creating: boolean
  sending: boolean
  cancelling: boolean
}

const EMPTY: Conversation = { after: null, items: [], notice: '', error: '', feedback: [] }

const NOTICES: Record<string, string> = {
  brief_running: '正在生成简报，请稍后再问',
  chat_running: '上一轮回答还在生成，请稍后再问',
  no_run: '还没有运行记录，稍后再问',
  chat_read_only: '该对话已只读',
}
const noticeOf = (code: string) => NOTICES[code] ?? errorText(code)

export const busy = (state: ChatState) => state.sending || state.creating || state.activeChatId !== null || state.cancelling

type Payload = { kind: string; text?: string; tool?: string; ref?: string | null; agent_session?: string }

export class ChatStore {
  private state: ChatState = {
    conversations: {},
    input: '',
    chips: [],
    focusPending: false,
    activeChatId: null,
    creating: false,
    sending: false,
    cancelling: false,
  }
  private listeners = new Set<() => void>()
  private sequence = 0
  private active: { chatId: string; itemKey: string; controller: AbortController } | null = null

  constructor(private client: QueryClient) {}

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }
  getState = () => this.state

  private set(patch: Partial<ChatState>) {
    this.state = { ...this.state, ...patch }
    for (const listener of this.listeners) listener()
  }
  private conversation(id: string): Conversation {
    return this.state.conversations[id] ?? EMPTY
  }
  private update(id: string, patch: Partial<Conversation>) {
    this.set({ conversations: { ...this.state.conversations, [id]: { ...this.conversation(id), ...patch } } })
  }
  private turn(id: string, itemKey: string): Turn | undefined {
    const item = this.conversation(id).items.find((i) => i.key === itemKey)
    return item?.role === 'assistant' ? item.turn : undefined
  }
  private updateTurn(id: string, itemKey: string, change: (turn: Turn) => Partial<Turn>) {
    this.update(id, {
      items: this.conversation(id).items.map((item) =>
        item.key === itemKey && item.role === 'assistant' ? { ...item, turn: { ...item.turn, ...change(item.turn) } } : item,
      ),
    })
  }

  setInput = (input: string) => this.set({ input })
  addChips = (chips: ContextChip[]) => this.set({ chips: [...this.state.chips, ...chips] })
  removeChip = (index: number) => this.set({ chips: this.state.chips.filter((_, i) => i !== index) })
  requestFocus = () => this.set({ focusPending: true })
  focused = () => this.set({ focusPending: false })
  /** A line about something done on a page, shown in the conversation on screen. */
  appendFeedback = (chatId: string, text: string) => this.update(chatId, { feedback: [...this.conversation(chatId).feedback, text] })

  private readOnly(id: string, detail?: ChatDetail): boolean {
    const row = this.client.getQueryData<ChatsData>(['chats'])?.chats.find((c) => c.chat_id === id)
    return row?.read_only ?? (detail ?? this.client.getQueryData<ChatDetail>(['chats', id]))?.chat.read_only ?? false
  }

  private listChanged() {
    void this.client.invalidateQueries({ queryKey: ['chats'], exact: true })
  }

  /** Starts a chat and opens it. Null when it could not be started; the reason is shown as a toast. */
  create = async (): Promise<string | null> => {
    if (this.state.creating) return null
    this.set({ creating: true })
    try {
      const { chat_id: id } = await createChat()
      await this.client.fetchQuery(chatQuery(id))
      window.location.hash = hrefOf({ kind: 'chat', chatId: id })
      this.listChanged()
      return id
    } catch (cause) {
      toast.error(cause instanceof Error && cause.message === 'no_runtime_selected' ? '还没有选定运行时，请先在设置里选择' : errorText(cause))
      return null
    } finally {
      this.set({ creating: false })
    }
  }

  /** Asks in `chatId`, or in a new chat when there is none. */
  send = async (chatId: string | null, draft = this.state.input): Promise<void> => {
    if (!draft.trim() || busy(this.state) || (chatId !== null && this.readOnly(chatId))) return
    this.set({ sending: true })
    try {
      const id = chatId ?? (await this.create())
      if (!id) return
      let detail: ChatDetail
      try {
        detail = await this.client.ensureQueryData(chatQuery(id))
      } catch (cause) {
        this.update(id, { error: errorText(cause) })
        return
      }
      if (this.readOnly(id, detail)) return
      await this.ask(id, draft, detail)
    } finally {
      this.set({ sending: false })
    }
  }

  private async ask(id: string, draft: string, detail: ChatDetail) {
    const chips = this.state.chips
    const text = formatPrefix(chips) + draft.trim()
    const before = this.conversation(id)
    const userKey = `live-${++this.sequence}`
    const answerKey = `live-${++this.sequence}`
    this.set({ input: '', chips: [] })
    this.update(id, {
      notice: '',
      error: '',
      after: before.after ?? Math.max(0, ...detail.messages.map((m) => m.seq)),
      items: [
        ...before.items,
        { key: userKey, role: 'user', text },
        { key: answerKey, role: 'assistant', history: false, turn: { text: '', blocks: [], finished: 'running', agentSession: null } },
      ],
    })
    const controller = new AbortController()
    this.active = { chatId: id, itemKey: answerKey, controller }
    this.set({ activeChatId: id })
    let wrote = false
    let refused = false
    try {
      const response = await sendMessage(id, text, controller.signal)
      if (!response.ok) {
        const data = (await response.json().catch(() => null)) as { error?: string } | null
        refused = true
        this.update(id, { notice: noticeOf(data?.error ?? `HTTP ${response.status}`), items: before.items, after: before.after })
        this.set({ input: draft, chips })
        return
      }
      await readEvents(
        response,
        (event) => {
          if (event.event === 'done') {
            if (this.turn(id, answerKey)?.finished === 'running') this.updateTurn(id, answerKey, () => ({ finished: 'done' }))
            return
          }
          wrote = this.frame(id, answerKey, JSON.parse(event.data) as Payload) || wrote
        },
        controller.signal,
      )
      if (this.turn(id, answerKey)?.finished === 'running') {
        this.updateTurn(id, answerKey, () => ({ finished: 'error' }))
        this.update(id, { error: '回答连接已结束，请重试' })
      }
    } catch (cause) {
      if ((cause as Error)?.name !== 'AbortError') {
        this.update(id, { error: errorText(cause) })
        this.updateTurn(id, answerKey, () => ({ finished: 'error' }))
      }
    } finally {
      // a frame that could not be handled leaves the stream open, and the server would keep the turn (and the lock)
      controller.abort()
      if (!refused) this.close(id, answerKey, wrote)
      this.active = null
      this.set({ activeChatId: null })
    }
  }

  /** One event of the stream; true when a writing tool finished. */
  private frame(id: string, key: string, payload: Payload): boolean {
    if (payload.kind === 'start') this.updateTurn(id, key, () => ({ agentSession: payload.agent_session ?? null }))
    else if (payload.kind === 'text') {
      const text = payload.text ?? ''
      this.updateTurn(id, key, (turn) => {
        const last = turn.blocks.at(-1)
        const blocks: Block[] =
          last?.kind === 'text' ? [...turn.blocks.slice(0, -1), { kind: 'text', text: last.text + text }] : [...turn.blocks, { kind: 'text', text }]
        return { text: turn.text + text, blocks }
      })
    } else if (payload.kind === 'tool_start') {
      const block: ToolBlock = { kind: 'tool', id: ++this.sequence, tool: payload.tool ?? '', ref: null, state: 'calling' }
      this.updateTurn(id, key, (turn) => ({ blocks: [...turn.blocks, block] }))
    } else if (payload.kind === 'tool_end') {
      const turn = this.turn(id, key)
      // only the first call of this tool still running: repeated calls have refs of their own
      const block = turn?.blocks.find((b): b is ToolBlock => b.kind === 'tool' && b.tool === payload.tool && b.state === 'calling')
      if (!turn || !block) return false
      const ref = payload.ref || null
      this.updateTurn(id, key, (t) => ({
        blocks: t.blocks.map((b) => (b === block ? { ...block, ref, state: ref ? 'ready' : 'untraceable' } : b)),
      }))
      if (!isMutatingTool(block.tool)) return false
      void this.refresh(id, turn.agentSession, ref, block.tool)
      return true
    } else if (payload.kind === 'error') {
      this.updateTurn(id, key, () => ({ finished: 'error' }))
      this.update(id, { error: payload.text ? noticeOf(payload.text) : '这一轮出错了' })
    } else if (payload.kind === 'cancelled') {
      this.updateTurn(id, key, () => ({ finished: 'cancelled' }))
      this.update(id, { notice: '已取消' })
    }
    return false
  }

  /** The pages a write changed are read again; a preview changed nothing. */
  private async refresh(id: string, agentSession: string | null, ref: string | null, tool: string) {
    if (agentSession && ref) {
      const call = await this.client.fetchQuery(toolCallQuery(id, agentSession, ref)).catch(() => null)
      if (call && writeStatus(tool, call.result, call.error) === 'preview') return
    }
    for (const queryKey of TOOL_INVALIDATES[tool]) void this.client.invalidateQueries({ queryKey })
  }

  private close(id: string, key: string, wrote: boolean) {
    const finished = this.turn(id, key)?.finished
    if (finished !== 'done') {
      const error = finished === 'cancelled' ? '已停止等待，调用结果未确认' : '调用未完成'
      this.updateTurn(id, key, (turn) => ({
        blocks: turn.blocks.map((b) => (b.kind === 'tool' && b.state === 'calling' ? { ...b, state: 'error', error } : b)),
      }))
    }
    if (wrote || finished === 'done') this.listChanged()
  }

  cancel = async (): Promise<void> => {
    const active = this.active
    if (!active || this.state.cancelling) return
    this.set({ cancelling: true })
    this.updateTurn(active.chatId, active.itemKey, () => ({ finished: 'cancelled' }))
    this.update(active.chatId, { notice: '已取消' })
    active.controller.abort()
    try {
      await cancelTurn(active.chatId)
    } catch {
      // best effort: the stream is closed already, and the server cancels when the client goes away
    } finally {
      this.set({ cancelling: false })
    }
  }
}
