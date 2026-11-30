// useApprovals — global approval store with explicit auth lifecycle.
//
// Maintains a single SSE connection to /api/approvals/stream ONLY while
// authenticated. Stops retrying on 401/403 and cleanly tears down on logout.
import { ref } from 'vue'
import { apiURL } from '../api/base'

export interface ApprovalRequest {
  id: string
  agentId: string
  sessionId?: string
  toolName: string
  input: any
  createdAt: string
  expiresAt: string
}

export interface ApprovalDecision {
  approved: boolean
  reason?: string
  by?: string
}

export interface ApprovalEvent {
  type: 'hello' | 'approval_snapshot' | 'approval_request' | 'approval_resolved' | 'approval_expired'
  request?: ApprovalRequest
  pending?: ApprovalRequest[]
  id?: string
  decision?: ApprovalDecision
}

const pending = ref<ApprovalRequest[]>([])
const lastEvent = ref<ApprovalEvent | null>(null)
const connected = ref(false)

let es: EventSource | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let started = false
let opening = false

function token(): string {
  return localStorage.getItem('aipanel_token') || ''
}

function clearReconnect() {
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
}

function teardownStream() {
  clearReconnect()
  connected.value = false
  if (es) {
    es.close()
    es = null
  }
}

function refresh() {
  const t = token()
  if (!t) {
    pending.value = []
    return
  }
  fetch(apiURL('/approvals/pending'), {
    headers: { 'Authorization': `Bearer ${t}` },
  })
    .then(r => {
      if (r.status === 401 || r.status === 403) {
        stopApprovals()
        return null
      }
      return r.ok ? r.json() : { pending: [] }
    })
    .then(j => {
      if (j) pending.value = j.pending || []
    })
    .catch(() => {})
}

function scheduleReconnect() {
  clearReconnect()
  if (!started || !token()) return
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null
    if (started && token()) void open()
  }, 5000)
}

async function open() {
  if (opening || es || !started) return
  const t = token()
  if (!t) {
    teardownStream()
    return
  }
  opening = true
  try {
    const response = await fetch(apiURL('/approvals/stream-ticket'), {
      method: 'POST',
      headers: { 'Authorization': `Bearer ${t}` },
    })
    if (response.status === 401 || response.status === 403) {
      stopApprovals()
      return
    }
    if (!response.ok) throw new Error('failed to issue approval stream credential')
    const payload = await response.json()
    if (!payload.ticket) throw new Error('missing approval stream credential')
    if (!started || !token()) return

    es = new EventSource(apiURL(`/approvals/stream?ticket=${encodeURIComponent(payload.ticket)}`), {
      withCredentials: false,
    } as any)
    es.onopen = () => {
      connected.value = true
      refresh()
    }
    es.onerror = () => {
      teardownStream()
      scheduleReconnect()
    }
    es.onmessage = (msg) => {
      try {
        const ev: ApprovalEvent = JSON.parse(msg.data)
        lastEvent.value = ev
        if ((ev.type === 'hello' || ev.type === 'approval_snapshot') && ev.pending) {
          pending.value = ev.pending
        } else if (ev.type === 'approval_request' && ev.request) {
          const exists = pending.value.find(p => p.id === ev.request!.id)
          if (!exists) pending.value.push(ev.request)
        } else if ((ev.type === 'approval_resolved' || ev.type === 'approval_expired') && ev.id) {
          pending.value = pending.value.filter(p => p.id !== ev.id)
          refresh()
        }
      } catch {}
    }
  } catch {
    teardownStream()
    scheduleReconnect()
  } finally {
    opening = false
  }
}

export function startApprovals() {
  if (!token()) return
  if (started && (es || opening)) return
  started = true
  refresh()
  void open()
}

export function stopApprovals() {
  started = false
  opening = false
  teardownStream()
  pending.value = []
  lastEvent.value = null
}

export function useApprovals() {
  if (token() && !started) {
    startApprovals()
  }
  return { pending, lastEvent, connected, refresh, start: startApprovals, stop: stopApprovals }
}

export async function approve(id: string, reason = '') {
  const t = token()
  if (!t) return false
  const resp = await fetch(apiURL(`/approvals/${encodeURIComponent(id)}/approve`), {
    method: 'POST',
    headers: {
      'Authorization': `Bearer ${t}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({ reason }),
  })
  if (resp.ok) refresh()
  return resp.ok
}

export async function deny(id: string, reason = '') {
  const t = token()
  if (!t) return false
  const resp = await fetch(apiURL(`/approvals/${encodeURIComponent(id)}/deny`), {
    method: 'POST',
    headers: {
      'Authorization': `Bearer ${t}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({ reason }),
  })
  if (resp.ok) refresh()
  return resp.ok
}
