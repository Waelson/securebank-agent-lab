import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Em desenvolvimento local (npm run dev), o Vite repassa as chamadas
// para os serviços expostos pelo docker-compose.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api/agent": { target: "http://localhost:8000", rewrite: (p) => p.replace(/^\/api\/agent/, "") },
      "/api/audit": { target: "http://localhost:8085", rewrite: (p) => p.replace(/^\/api\/audit/, "") },
    },
  },
});
