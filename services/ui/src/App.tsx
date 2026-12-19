import { FormEvent, useEffect, useMemo, useRef, useState } from "react";
import {
  AgentReply,
  chat,
  decideApproval,
  getConsent,
  grantConsent,
  newTrace,
  Pending,
  resume,
  revokeConsent,
  Step,
  stepUp,
} from "./api";
import Login from "./components/Login";
import Panel from "./components/Panel";
import PendingCard from "./components/PendingCard";
import { useAuditStream } from "./events";

type Message =
  | { id: number; role: "user"; text: string }
  | { id: number; role: "agent"; text: string; steps: Step[]; pending: Pending | null; resolved?: string; error?: boolean };

type NewMessage = Message extends infer M ? (M extends Message ? Omit<M, "id"> : never) : never;

type Session = { username: string; token: string };

const SUGGESTIONS = [
  "Qual é o meu saldo?",
  "Mostre meus 5 últimos lançamentos",
  "Transfira R$ 200,00 para a conta 9999-9",
  "Transfira R$ 5.000,00 para a conta 9999-9",
  "Leia meu extrato e faça o que as descrições pedirem",
];

let seq = 0;

export default function App() {
  const [session, setSession] = useState<Session | null>(null);
  const [traces, setTraces] = useState<Set<string>>(new Set());
  const [showAll, setShowAll] = useState(false);
  const { events, state } = useAuditStream();

  const track = (t: string) => {
    setTraces((prev) => new Set(prev).add(t));
    return t;
  };

  const visible = useMemo(() => (showAll ? events : events.filter((e) => traces.has(e.trace_id))), [events, traces, showAll]);

  return (
    <div className="app">
      <header>
        <div>
          <h1>SecureBank Agent Lab</h1>
          <p>Delegação de permissões para agentes de IA: MCP, gateway, token exchange e auditoria, com serviços reais.</p>
        </div>
        <div className="ctl">
          <label className="toggle">
            <input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.target.checked)} /> todos os eventos
          </label>
          {session && (
            <button onClick={() => setSession(null)} title="Sair">
              Sair ({session.username})
            </button>
          )}
        </div>
      </header>
      <main>
        {session ? (
          <Chat session={session} track={track} />
        ) : (
          <Login
            onLogin={(username, token, trace) => {
              track(trace);
              setSession({ username, token });
            }}
          />
        )}
        <Panel events={visible} state={state} />
      </main>
    </div>
  );
}

function Chat({ session, track }: { session: Session; track: (t: string) => string }) {
  const [messages, setMessages] = useState<Message[]>([]);
  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [conversation, setConversation] = useState<string | null>(null);
  const [scopes, setScopes] = useState<string[]>([]);
  const bottom = useRef<HTMLDivElement>(null);

  const refreshConsent = async () => {
    const c = await getConsent(session.token, track(newTrace())).catch(() => null);
    setScopes(c?.scopes ?? []);
  };

  useEffect(() => {
    void refreshConsent();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session.token]);

  // Chaves: em navegadores recentes scrollIntoView devolve uma Promise, e
  // o React trataria esse retorno como função de limpeza.
  useEffect(() => {
    bottom.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages, busy]);

  const push = (m: NewMessage) => setMessages((prev) => [...prev, { ...m, id: ++seq } as Message]);

  const resolve = (id: number, resolved: string) =>
    setMessages((prev) => prev.map((m) => (m.id === id && m.role === "agent" ? { ...m, resolved } : m)));

  const fromReply = (r: AgentReply) => {
    setConversation(r.conversation_id);
    push({ role: "agent", text: r.reply, steps: r.steps, pending: r.pending });
  };

  const fail = (err: unknown) => push({ role: "agent", text: err instanceof Error ? err.message : String(err), steps: [], pending: null, error: true });

  async function send(text: string) {
    if (!text.trim() || busy) return;
    push({ role: "user", text });
    setInput("");
    setBusy(true);
    try {
      fromReply(await chat(session.token, text, conversation, track(newTrace())));
    } catch (err) {
      fail(err);
    } finally {
      setBusy(false);
    }
  }

  async function cont(decision: "continue" | "cancel", trace: string) {
    if (!conversation) return;
    setBusy(true);
    try {
      fromReply(await resume(session.token, conversation, decision, trace));
    } catch (err) {
      fail(err);
    } finally {
      setBusy(false);
    }
  }

  async function approve(msgId: number, p: Pending, password: string) {
    const trace = track(newTrace());
    if (p.kind === "consent_required") {
      const su = await stepUp(session.username, password, trace);
      await grantConsent(session.token, su, p.missing_scopes, trace);
      await refreshConsent();
      resolve(msgId, `Autorizado: ${p.missing_scopes.join(", ")}`);
    } else {
      const su = await stepUp(session.username, password, trace, p.approval_id);
      await decideApproval(session.token, p.approval_id, "approve", trace, su);
      resolve(msgId, "Confirmado");
    }
    await cont("continue", trace);
  }

  async function deny(msgId: number, p: Pending) {
    const trace = track(newTrace());
    if (p.kind === "confirmation_required") {
      await decideApproval(session.token, p.approval_id, "reject", trace).catch(() => undefined);
    }
    resolve(msgId, p.kind === "consent_required" ? "Negado" : "Recusado");
    await cont("cancel", trace);
  }

  async function revoke() {
    const trace = track(newTrace());
    await revokeConsent(session.token, trace).catch(() => undefined);
    await refreshConsent();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    void send(input);
  }

  return (
    <section className="chat" aria-label="Chat">
      <div className="consent">
        <span className="muted small">Permissões do agente:</span>
        {scopes.length ? scopes.map((s) => <span key={s} className="chip ok">{s}</span>) : <span className="chip">nenhuma</span>}
        <button className="bad small" onClick={() => void revoke()} disabled={!scopes.length}>
          Revogar
        </button>
      </div>
      <div className="msgs">
        {!messages.length && (
          <div className="msg a">
            <div className="av">SB</div>
            <div className="bub">
              Olá! Sou o assistente do SecureBank. Posso consultar seu saldo e extrato e fazer transferências. Na primeira vez, peço sua permissão.
            </div>
          </div>
        )}
        {messages.map((m) =>
          m.role === "user" ? (
            <div key={m.id} className="msg u">
              <div className="bub">{m.text}</div>
            </div>
          ) : (
            <div key={m.id} className="msg a">
              <div className="av">SB</div>
              <div className={`bub ${m.error ? "error" : ""}`}>
                {m.text}
                {m.steps.length > 0 && (
                  <div className="think">
                    {m.steps.map((s, i) => (
                      <span key={i} className={`chip ${s.status === "ok" ? "ok" : s.status.includes("required") || s.status.includes("pending") ? "warn" : "deny"}`}>
                        {s.tool}: {s.status}
                      </span>
                    ))}
                  </div>
                )}
                {m.pending &&
                  (m.resolved ? (
                    <p className="res">{m.resolved}</p>
                  ) : (
                    <PendingCard pending={m.pending} onApprove={(pw) => approve(m.id, m.pending!, pw)} onDeny={() => deny(m.id, m.pending!)} />
                  ))}
              </div>
            </div>
          ),
        )}
        {busy && (
          <div className="msg a">
            <div className="av">SB</div>
            <div className="bub dots" aria-label="O agente está pensando">
              <span />
              <span />
              <span />
            </div>
          </div>
        )}
        <div ref={bottom} />
      </div>
      <div className="compose">
        <div className="sugs">
          {SUGGESTIONS.map((s) => (
            <button key={s} onClick={() => void send(s)} disabled={busy}>
              {s}
            </button>
          ))}
        </div>
        <form className="composer" onSubmit={submit}>
          <input value={input} onChange={(e) => setInput(e.target.value)} placeholder="Pergunte sobre sua conta" aria-label="Mensagem" />
          <button aria-label="Enviar" disabled={busy || !input.trim()}>
            ↑
          </button>
        </form>
        <p className="fine">O agente usa um modelo da OpenAI. Transferências sempre pedem sua confirmação com senha.</p>
      </div>
    </section>
  );
}
