import { useEffect, useState } from "react";

// Casca inicial da UI: chat à esquerda e painel ao vivo à direita.
// Por enquanto o painel só mostra a saúde dos serviços; o chat e os
// eventos em tempo real entram nos próximos pull requests.

type Health = "verificando" | "ok" | "indisponível";

const services: { name: string; path: string }[] = [
  { name: "Agente", path: "/api/agent/healthz" },
  { name: "Auditoria", path: "/api/audit/healthz" },
];

export default function App() {
  const [health, setHealth] = useState<Record<string, Health>>({});

  useEffect(() => {
    services.forEach(async (s) => {
      try {
        const res = await fetch(s.path);
        setHealth((h) => ({ ...h, [s.name]: res.ok ? "ok" : "indisponível" }));
      } catch {
        setHealth((h) => ({ ...h, [s.name]: "indisponível" }));
      }
    });
  }, []);

  return (
    <div className="layout">
      <section className="chat">
        <h1>SecureBank</h1>
        <p className="muted">O chat com o agente chega no próximo pull request.</p>
      </section>
      <aside className="panel">
        <h2>Painel ao vivo</h2>
        <ul>
          {services.map((s) => (
            <li key={s.name}>
              {s.name}: <strong>{health[s.name] ?? "verificando"}</strong>
            </li>
          ))}
        </ul>
      </aside>
    </div>
  );
}
