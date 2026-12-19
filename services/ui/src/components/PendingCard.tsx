import { FormEvent, useState } from "react";
import type { Pending } from "../api";

const SCOPE_TEXT: Record<string, string> = {
  "saldo:read": "consultar seu saldo",
  "extrato:read": "consultar seu extrato",
  "transferencia:write": "fazer transferências (cada uma ainda pede sua confirmação)",
  "cartao:read": "consultar seu cartão",
};

type Props = {
  pending: Pending;
  onApprove: (password: string) => Promise<void>;
  onDeny: () => Promise<void>;
};

// Cartão de aprovação just-in-time ou de confirmação. Aprovar sempre pede
// a senha de novo (step-up): é isso que o agente não consegue fazer.
export default function PendingCard({ pending, onApprove, onDeny }: Props) {
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  function approve(e: FormEvent) {
    e.preventDefault();
    void run(() => onApprove(password));
  }

  const consent = pending.kind === "consent_required";
  return (
    <form className={`card ${consent ? "jit" : "tx"}`} onSubmit={approve}>
      {consent ? (
        <>
          <h3>O agente precisa de uma permissão nova</h3>
          <p>Para usar <code>{pending.tool}</code>, ele pede permissão para:</p>
          <ul>
            {pending.missing_scopes.map((s) => (
              <li key={s}>
                <code>{s}</code>: {SCOPE_TEXT[s] ?? s}
              </li>
            ))}
          </ul>
        </>
      ) : (
        <>
          <h3>Confirme a operação</h3>
          <p className="summary">{pending.summary}</p>
          <p className="muted small">Vale uma vez, só para estes valores, por 5 minutos.</p>
        </>
      )}
      <label className="pw">
        Digite sua senha para {consent ? "autorizar" : "confirmar"}
        <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" disabled={busy} />
      </label>
      {error && <p className="error">{error}</p>}
      <div className="row">
        <button className="pri" disabled={busy || !password}>
          {consent ? "Autorizar" : "Confirmar"}
        </button>
        <button type="button" className="bad" disabled={busy} onClick={() => void run(onDeny)}>
          {consent ? "Negar" : "Recusar"}
        </button>
      </div>
    </form>
  );
}
