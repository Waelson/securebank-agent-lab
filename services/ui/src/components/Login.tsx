import { FormEvent, useState } from "react";
import { login, newTrace } from "../api";

type Props = { onLogin: (username: string, token: string, trace: string) => void };

export default function Login({ onLogin }: Props) {
  const [username, setUsername] = useState("ana");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const trace = newTrace();
    try {
      const r = await login(username, password, trace);
      onLogin(username, r.access_token, trace);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="login">
      <form className="login-card" onSubmit={submit}>
        <h1>SecureBank</h1>
        <p className="muted">Entre para conversar com o agente. Os dados são fictícios.</p>
        <label>
          Usuário
          <select value={username} onChange={(e) => setUsername(e.target.value)}>
            <option value="ana">ana (saldo, extrato, transferência)</option>
            <option value="bruno">bruno (saldo e extrato)</option>
          </select>
        </label>
        <label>
          Senha
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
        </label>
        <p className="muted small">É o valor de DEMO_USER_PASSWORD no .env.</p>
        {error && <p className="error">{error}</p>}
        <button className="pri" disabled={busy || !password}>
          {busy ? "Entrando..." : "Entrar"}
        </button>
      </form>
    </div>
  );
}
