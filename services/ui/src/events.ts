import { useEffect, useState } from "react";

export type AuditEvent = {
  id: number;
  ts: string;
  trace_id: string;
  source: string;
  target?: string;
  type: string;
  decision?: "allowed" | "denied" | "pending";
  detail?: Record<string, any>;
};

export type StreamState = "conectando" | "ao vivo" | "reconectando";

// Assina o stream SSE da auditoria. O EventSource reconecta sozinho e
// manda o Last-Event-ID, então nenhum evento se perde numa queda curta.
export function useAuditStream(max = 400) {
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [state, setState] = useState<StreamState>("conectando");

  useEffect(() => {
    const es = new EventSource("/api/audit/events/stream?replay=100");
    es.onopen = () => setState("ao vivo");
    es.onerror = () => setState("reconectando");
    es.addEventListener("audit", (msg) => {
      const ev = JSON.parse((msg as MessageEvent).data) as AuditEvent;
      setEvents((prev) => (prev.some((e) => e.id === ev.id) ? prev : [...prev, ev].slice(-max)));
    });
    return () => es.close();
  }, [max]);

  return { events, state };
}
