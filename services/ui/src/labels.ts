import type { AuditEvent } from "./events";

export type NodeId = "ui" | "agent" | "model" | "mcp-server" | "tool-gateway" | "auth-server" | "account-api" | "audit";

export const NODES: { id: NodeId; label: string; short: string }[] = [
  { id: "ui", label: "Usuário", short: "U" },
  { id: "agent", label: "Agente", short: "AG" },
  { id: "model", label: "Modelo", short: "LLM" },
  { id: "mcp-server", label: "MCP", short: "MCP" },
  { id: "tool-gateway", label: "Gateway", short: "GW" },
  { id: "auth-server", label: "Autorização", short: "AS" },
  { id: "account-api", label: "API conta", short: "API" },
  { id: "audit", label: "Auditoria", short: "AU" },
];

const brl = (v: unknown) => (typeof v === "string" ? `R$ ${v.replace(".", ",")}` : "");

// Texto curto, em português, para cada tipo de evento.
export function describe(e: AuditEvent): string {
  const d = e.detail ?? {};
  switch (e.type) {
    case "chat_message":
      return "Mensagem do usuário chega ao agente";
    case "mcp_tools_list":
      return `Agente pede tools/list: ${(d.tools ?? []).join(", ") || "nenhuma"}`;
    case "model_request":
      return `Agente consulta o modelo (${d.model ?? ""})`;
    case "model_response":
      return d.tool_calls?.length ? `Modelo sugere ${d.tool_calls.map((c: any) => c.name).join(", ")}` : "Modelo responde em texto";
    case "mcp_call":
      return `Agente chama tools/call: ${d.tool}${d.approval_id ? " (com confirmação)" : ""}`;
    case "mcp_result":
      return `Agente recebe o resultado de ${d.tool}: ${d.status}`;
    case "awaiting_user":
      return d.kind === "consent_required" ? `Agente pausa: falta consentimento para ${(d.missing_scopes ?? []).join(", ")}` : `Agente pausa: aguardando confirmação`;
    case "pending_cancelled":
      return `Usuário não autorizou ${d.tool}`;
    case "mcp_request":
      return e.decision === "denied" ? `MCP recusa na entrada: ${d.reason}` : `MCP valida os tokens e recebe ${d.method}`;
    case "tools_list":
      return `Gateway filtra o catálogo: ${d.visible} visíveis${d.hidden?.length ? `, ocultas ${d.hidden.join(", ")}` : ""}`;
    case "tool_invoke":
      return `Gateway recebe ${d.tool} de ${d.act} em nome de ${d.sub}`;
    case "policy":
      switch (d.check) {
        case "scope_mapping":
          return `Mapeamento: ${d.tool} exige ${d.scope}`;
        case "limit":
          return `Limite: ${brl(d.amount)} dentro de ${brl(d.limit)}`;
        case "consent":
          return `Consentimento inclui ${d.scope}`;
        case "human_confirmation":
          return `Confirmação humana válida (${d.approval_id})`;
      }
      return `Política: ${d.check}`;
    case "confirmation_required":
      return `Pede confirmação: ${d.summary}`;
    case "confirmation":
      return e.decision === "allowed" ? `Usuário confirmou com step-up: ${d.summary}` : `Confirmação recusada${d.reason ? `: ${d.reason}` : ""}`;
    case "token_exchange":
      if (e.source === "auth-server") {
        return e.decision === "allowed" ? `Emite token reduzido: ${d.scope}, ${d.expires_in}s` : `Exchange negado: ${d.reason}`;
      }
      return e.decision === "allowed" ? `Token exchange (RFC 8693) para ${d.token?.scope}${d.single_use ? ", uso único" : ""}` : `Token exchange negado: ${d.reason}`;
    case "delegated_token_expired":
      return "Token reduzido expirou: novo exchange";
    case "api_call":
      return `Gateway chama ${d.method} ${d.path} → ${d.status}${d.cached_token ? " (token reaproveitado)" : ""}`;
    case "api_request":
      return e.decision === "allowed" ? `API valida o token de novo: ${d.scope}` : `API recusa: ${d.description ?? d.reason}`;
    case "transfer":
      return e.decision === "allowed" ? `API executa a transferência de ${brl(d.valor)}` : `Transferência falhou: ${d.reason}`;
    case "masking":
      return `Gateway mascara ${(d.fields ?? []).join(", ")}`;
    case "tool_result":
      return e.decision === "allowed" ? `Gateway devolve o resultado de ${d.tool}` : `Gateway nega ${d.tool}: ${d.reason}`;
    case "login":
      return e.decision === "allowed" ? `Login de ${d.sub}` : "Login recusado";
    case "step_up":
      return `Reautenticação (step-up) de ${d.sub}`;
    case "consent_granted":
      return e.decision === "allowed" ? `Consentimento: ${(d.scopes ?? []).join(", ")}` : `Consentimento recusado: ${d.reason}`;
    case "consent_revoked":
      return `Consentimento revogado`;
    case "actor_token":
      return `Agente obtém o próprio token (${d.client_id})`;
    case "introspect":
      return `Introspecção: token inativo (${d.reason})`;
    case "token_revoked":
      return `Token revogado (${d.jti})`;
  }
  return e.type;
}

// De onde para onde desenhar a interação no painel.
export function edge(e: AuditEvent): { from: NodeId; to?: NodeId } {
  const known = (s?: string): NodeId | undefined => NODES.find((n) => n.id === s)?.id;
  const from = known(e.source) ?? "audit";
  if (e.type === "chat_message") return { from: "ui", to: "agent" };
  if (["login", "step_up", "consent_granted", "consent_revoked"].includes(e.type)) return { from: "ui", to: "auth-server" };
  if (e.type === "confirmation") return { from: "ui", to: "tool-gateway" };
  const to = known(e.target);
  return { from, to: to && to !== from ? to : undefined };
}
