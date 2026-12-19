import { useEffect, useMemo, useState } from "react";
import type { AuditEvent, StreamState } from "../events";
import { describe, edge, NODES } from "../labels";

type Props = { events: AuditEvent[]; state: StreamState };
type Tab = "timeline" | "token" | "raw";

const NAMES = Object.fromEntries(NODES.map((n) => [n.id, n.label])) as Record<string, string>;

export default function Panel({ events, state }: Props) {
  const [tab, setTab] = useState<Tab>("timeline");
  const last = events[events.length - 1];
  const active = last ? edge(last) : null;
  const denied = last?.decision === "denied";

  const token = useMemo(() => {
    for (let i = events.length - 1; i >= 0; i--) {
      const e = events[i];
      if (e.type === "token_exchange" && e.source === "tool-gateway" && e.decision === "allowed" && e.detail?.token) {
        return { claims: e.detail.token as Record<string, any>, singleUse: Boolean(e.detail.single_use) };
      }
    }
    return null;
  }, [events]);

  return (
    <section className="trace" aria-label="Painel ao vivo">
      <div className="nodes">
        {NODES.map((n) => {
          const cls = active?.from === n.id ? (denied ? "deny" : "from") : active?.to === n.id ? (denied ? "deny" : "to") : "";
          return (
            <div key={n.id} className={`node ${cls}`}>
              <i>{n.short}</i>
              {n.label}
            </div>
          );
        })}
      </div>
      <div className="tabs" role="tablist">
        {([
          ["timeline", "Linha do tempo", events.length],
          ["token", "Token reduzido", token ? 1 : 0],
          ["raw", "Auditoria", events.length],
        ] as const).map(([id, label, n]) => (
          <button key={id} role="tab" aria-selected={tab === id} onClick={() => setTab(id)}>
            {label}
            <span className="n">{n}</span>
          </button>
        ))}
        <span className={`live ${state === "ao vivo" ? "on" : ""}`}>{state}</span>
      </div>
      <div className="pane">
        {tab === "timeline" && <Timeline events={events} />}
        {tab === "token" && <TokenView token={token} />}
        {tab === "raw" && <Raw events={events} />}
      </div>
    </section>
  );
}

function Timeline({ events }: { events: AuditEvent[] }) {
  if (!events.length) return <p className="note">Os eventos reais dos serviços aparecem aqui assim que você conversar com o agente.</p>;
  return (
    <ol className="steps">
      {events
        .slice()
        .reverse()
        .map((e) => {
          const { from, to } = edge(e);
          const cls = e.decision === "denied" ? "deny" : e.decision === "pending" ? "warn" : e.type === "token_exchange" ? "tok" : "ok";
          return (
            <li key={e.id} className={`step ${cls}`}>
              <div className="hd">
                <b>{NAMES[from] ?? from}</b>
                {to && <>→ <b>{NAMES[to] ?? to}</b></>}
                <span className={`chip ${e.decision === "denied" ? "deny" : e.decision === "pending" ? "warn" : "info"}`}>{e.type}</span>
                <span>{new Date(e.ts).toLocaleTimeString("pt-BR")}</span>
              </div>
              <div className="lb">{describe(e)}</div>
            </li>
          );
        })}
    </ol>
  );
}

function TokenView({ token }: { token: { claims: Record<string, any>; singleUse: boolean } | null }) {
  const [now, setNow] = useState(Date.now() / 1000);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now() / 1000), 500);
    return () => clearInterval(t);
  }, []);
  if (!token) return <p className="note">Nenhum token reduzido emitido ainda. Ele aparece quando o gateway faz o token exchange.</p>;
  const { exp, iat } = token.claims as { exp: number; iat: number };
  const total = Math.max(1, exp - iat);
  const left = Math.max(0, exp - now);
  const dead = left <= 0;
  return (
    <div className={`tk ${dead ? "dead" : ""}`}>
      <div className="top">
        <h2>Token reduzido (RFC 8693)</h2>
        <span className={`chip ${dead ? "deny" : "ok"}`}>{dead ? "expirado" : `expira em ${Math.ceil(left)}s`}</span>
      </div>
      <p className="sub">
        Emitido pelo servidor de autorização para o gateway. {token.singleUse ? "De uso único: revogado logo após a transferência." : "Reaproveitado em leituras até expirar."} O token
        em si nunca sai do gateway; aqui aparecem só as claims.
      </p>
      <div className="bar">
        <i style={{ width: `${(left / total) * 100}%` }} />
      </div>
      <pre>{JSON.stringify(token.claims, null, 2)}</pre>
    </div>
  );
}

function Raw({ events }: { events: AuditEvent[] }) {
  if (!events.length) return <p className="note">Sem eventos ainda.</p>;
  return (
    <div className="au">
      {events
        .slice()
        .reverse()
        .map((e) => (
          <div key={e.id}>
            <span className="t">{new Date(e.ts).toLocaleTimeString("pt-BR")}</span>
            <span className={e.decision === "denied" ? "d" : e.decision === "allowed" ? "a" : "t"}>{e.decision ?? "-"}</span>
            <span>
              {e.source} {e.type} {e.detail ? JSON.stringify(e.detail) : ""}
            </span>
          </div>
        ))}
    </div>
  );
}
