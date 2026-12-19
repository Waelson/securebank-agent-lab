import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Em desenvolvimento local (npm run dev), o Vite repassa as chamadas para
// os serviços expostos pelo docker-compose, como o nginx faz na imagem.
const to = (target: string, prefix: string, rewriteTo = "") => ({
  target,
  changeOrigin: true,
  rewrite: (p: string) => p.replace(new RegExp(`^${prefix}`), rewriteTo),
});

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api/agent": to("http://localhost:8000", "/api/agent"),
      "/api/auth": to("http://localhost:8082", "/api/auth"),
      "/api/gateway/approvals": to("http://localhost:8083", "/api/gateway/approvals", "/approvals"),
      "/api/audit": to("http://localhost:8085", "/api/audit"),
    },
  },
});
