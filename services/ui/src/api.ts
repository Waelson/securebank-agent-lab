// Chamadas da UI. Todas passam pelo nginx (ou pelo proxy do Vite) e
// levam um X-Trace-Id gerado aqui, para o painel seguir a conversa.

export type Pending =
  | { kind: "consent_required"; tool: string; arguments: Record<string, unknown>; missing_scopes: string[] }
  | { kind: "confirmation_required"; tool: string; arguments: Record<string, unknown>; approval_id: string; summary: string };

export type Step = { tool: string; arguments: Record<string, unknown>; status: string; detail: Record<string, unknown> };

export type AgentReply = {
  conversation_id: string;
  trace_id: string;
  reply: string;
  pending: Pending | null;
  steps: Step[];
};

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

export function newTrace(): string {
  const b = new Uint8Array(8);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

async function call<T>(url: string, init: RequestInit, trace: string): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("X-Trace-Id", trace);
  const res = await fetch(url, { ...init, headers });
  const text = await res.text();
  let body: any = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    body = { message: text };
  }
  if (!res.ok) {
    const msg = body?.error_description || body?.detail || body?.message || body?.error || `HTTP ${res.status}`;
    throw new ApiError(res.status, String(msg));
  }
  return body as T;
}

const form = (data: Record<string, string>) => ({
  method: "POST",
  headers: { "Content-Type": "application/x-www-form-urlencoded" },
  body: new URLSearchParams(data).toString(),
});

const json = (method: string, token: string, data?: unknown, extra: Record<string, string> = {}) => ({
  method,
  headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}`, ...extra },
  body: data === undefined ? undefined : JSON.stringify(data),
});

type TokenResponse = { access_token: string; expires_in: number; scope?: string };

export const AGENT_CLIENT_ID = "securebank-agent";

export function login(username: string, password: string, trace: string) {
  return call<TokenResponse>("/api/auth/token", form({ grant_type: "password", client_id: "securebank-ui", username, password }), trace);
}

// Reautenticação: token curto, de uso único, que só quem sabe a senha obtém.
export async function stepUp(username: string, password: string, trace: string, approvalId = "") {
  const data: Record<string, string> = { grant_type: "password", client_id: "securebank-ui", username, password, purpose: "step_up" };
  if (approvalId) data.approval_id = approvalId;
  const r = await call<TokenResponse>("/api/auth/token", form(data), trace);
  return r.access_token;
}

export type Consent = { consent_id: string; scopes: string[] };

export async function getConsent(token: string, trace: string): Promise<Consent | null> {
  try {
    return await call<Consent>(`/api/auth/consent?client_id=${AGENT_CLIENT_ID}`, json("GET", token), trace);
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}

export function grantConsent(token: string, stepUpToken: string, scopes: string[], trace: string) {
  return call<Consent>("/api/auth/consent", json("POST", token, { client_id: AGENT_CLIENT_ID, scopes }, { "X-Step-Up-Token": stepUpToken }), trace);
}

export function revokeConsent(token: string, trace: string) {
  return call<Consent>(`/api/auth/consent?client_id=${AGENT_CLIENT_ID}`, json("DELETE", token), trace);
}

export function decideApproval(token: string, id: string, decision: "approve" | "reject", trace: string, stepUpToken = "") {
  const extra: Record<string, string> = stepUpToken ? { "X-Step-Up-Token": stepUpToken } : {};
  return call<{ status: string }>(`/api/gateway/approvals/${encodeURIComponent(id)}`, json("POST", token, { decision }, extra), trace);
}

export function chat(token: string, message: string, conversationId: string | null, trace: string) {
  return call<AgentReply>("/api/agent/chat", json("POST", token, { message, conversation_id: conversationId }), trace);
}

export function resume(token: string, conversationId: string, decision: "continue" | "cancel", trace: string) {
  return call<AgentReply>(`/api/agent/chat/${encodeURIComponent(conversationId)}/resume`, json("POST", token, { decision }), trace);
}
