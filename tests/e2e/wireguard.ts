import { generateKeyPairSync } from "node:crypto";
import { createSocket } from "node:dgram";
import { expect, type Page } from "@playwright/test";

export function wireguardKeyPair() {
  const { privateKey } = generateKeyPairSync("x25519");
  const { d, x } = privateKey.export({ format: "jwk" });
  if (!d || !x) throw new Error("Missing X25519 key material");
  return {
    privateKey: Buffer.from(d, "base64url").toString("base64"),
    publicKey: Buffer.from(x, "base64url").toString("base64"),
  };
}

export async function unusedLoopbackUdpPort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const socket = createSocket("udp4");
    socket.once("error", reject);
    socket.bind(0, "127.0.0.1", () => {
      const { port } = socket.address();
      socket.close(() => resolve(port));
    });
  });
}

// Start waiting only once confirmation is visible. A premature POST must fail the test.
export async function confirmPeerUpdate(
  page: Page,
  inboundId: number,
  action: "Confirm" | "Delete" = "Confirm",
  sync: "synced" | "pending" = "synced",
) {
  const dialog = page.locator(".ant-modal-confirm:visible");
  await expect(dialog).toHaveCount(1);
  if (action === "Confirm") {
    await expect(dialog).toContainText("Rebuild WireGuard inbound?");
  }
  const [response] = await Promise.all([
    page.waitForResponse(
      (result) =>
        new URL(result.url()).pathname.endsWith(`/panel/api/inbounds/update/${inboundId}`) &&
        result.request().method() === "POST",
    ),
    dialog.getByRole("button", { name: action, exact: true }).click(),
  ]);
  await expect(dialog).toBeHidden();
  expect(response.status()).toBe(200);
  const body = await response.json();
  expect(body.success, body.msg).toBe(true);
  expect(await response.headerValue("X-Xray-Sync")).toBe(sync);
}
