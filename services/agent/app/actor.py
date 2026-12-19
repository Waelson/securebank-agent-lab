"""Token do próprio agente (actor token), obtido com client_credentials."""

from __future__ import annotations

import time

import httpx


class ActorTokenProvider:
    def __init__(self, auth_url: str, client_id: str, client_secret: str, client: httpx.AsyncClient) -> None:
        self.auth_url = auth_url.rstrip("/")
        self.client_id = client_id
        self.client_secret = client_secret
        self.client = client
        self._token = ""
        self._exp = 0.0

    async def get(self) -> str:
        # Renova com 30 segundos de folga.
        if self._token and time.time() < self._exp - 30:
            return self._token
        resp = await self.client.post(
            f"{self.auth_url}/token",
            data={"grant_type": "client_credentials"},
            auth=(self.client_id, self.client_secret),
        )
        resp.raise_for_status()
        body = resp.json()
        self._token = body["access_token"]
        self._exp = time.time() + int(body.get("expires_in", 60))
        return self._token
