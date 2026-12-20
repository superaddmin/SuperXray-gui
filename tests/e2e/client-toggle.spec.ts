import { expect, test, type Locator, type Page } from "@playwright/test";
import { confirmPeerUpdate, unusedLoopbackUdpPort, wireguardKeyPair } from "./wireguard";

const requiredEnv = [
  "SUPERXRAY_E2E_BASE_URL",
  "SUPERXRAY_E2E_USERNAME",
  "SUPERXRAY_E2E_PASSWORD",
];

const missingEnv = requiredEnv.filter((key) =>
  isUnsetOrPlaceholder(process.env[key]),
);
const mutationDisabled = process.env.SUPERXRAY_E2E_MUTATION !== "1";

test.skip(
  missingEnv.length > 0,
  `Missing or placeholder E2E env: ${missingEnv.join(", ")}`,
);

const csrfTokens = new WeakMap<Page, string>();

type APIInboundSnapshot = {
  id: number;
  protocol?: string;
  remark?: string;
  settings?: string | Record<string, unknown>;
};

type JsonResponse = {
  status(): number;
  json(): Promise<unknown>;
};

type LegacyResponseBody = {
  success?: boolean;
  msg?: string;
  obj?: unknown;
};

function isUnsetOrPlaceholder(value: string | undefined): boolean {
  return !value || /<[^>]+>/.test(value);
}

function appUrl(path = ""): string {
  const base = new URL(process.env.SUPERXRAY_E2E_BASE_URL as string);
  if (!base.pathname.endsWith("/")) {
    base.pathname = `${base.pathname}/`;
  }
  return new URL(path.replace(/^\//, ""), base).toString();
}

async function readCsrfToken(page: Page): Promise<string> {
  return page.evaluate(() => {
    const globalWindow = window as typeof window & {
      __SUPERXRAY_CSRF_TOKEN__?: string;
      __SUPERXRAY_UI_CONFIG__?: { csrfToken?: string };
    };
    return (
      globalWindow.__SUPERXRAY_UI_CONFIG__?.csrfToken ||
      globalWindow.__SUPERXRAY_CSRF_TOKEN__ ||
      ""
    );
  });
}

function requestHeaders(page: Page): Record<string, string> {
  const token = csrfTokens.get(page);
  return {
    Origin: new URL(page.url()).origin,
    ...(token ? { "X-CSRF-Token": token } : {}),
  };
}

async function expectJsonSuccess(response: JsonResponse) {
  expect(response.status()).toBe(200);
  const body = (await response.json()) as LegacyResponseBody;
  expect(
    body.success,
    body.msg ?? "API response should be successful",
  ).not.toBe(false);
  return body;
}

async function login(page: Page) {
  await page.goto(appUrl("panel/login"));
  await page
    .getByLabel("Username", { exact: true })
    .fill(process.env.SUPERXRAY_E2E_USERNAME as string);
  await page
    .getByLabel("Password", { exact: true })
    .fill(process.env.SUPERXRAY_E2E_PASSWORD as string);

  const twoFactorInput = page.getByLabel("Two-factor code", { exact: true });
  if (
    (await twoFactorInput.count()) > 0 &&
    (await twoFactorInput.isVisible())
  ) {
    const code = process.env.SUPERXRAY_E2E_TOTP;
    test.skip(
      !code,
      "SUPERXRAY_E2E_TOTP is required when two-factor auth is enabled",
    );
    await twoFactorInput.fill(code as string);
  }

  await Promise.all([
    page.waitForURL(/\/panel\/?$/),
    page.getByRole("button", { name: "Sign in", exact: true }).click(),
  ]);
  await expect(page.locator("#app")).toBeVisible();
  csrfTokens.set(page, await readCsrfToken(page));
}

async function postForm(
  page: Page,
  path: string,
  form: Record<string, string | number | boolean>,
) {
  return expectJsonSuccess(
    await page.request.post(appUrl(path), {
      form,
      headers: requestHeaders(page),
    }),
  );
}

async function getInbound(
  page: Page,
  inboundId: number,
): Promise<APIInboundSnapshot> {
  const body = await expectJsonSuccess(
    await page.request.get(appUrl("panel/api/inbounds/list"), {
      headers: requestHeaders(page),
    }),
  );
  const inbound = (body.obj as APIInboundSnapshot[] | undefined)?.find(
    (item) => item.id === inboundId,
  );
  expect(inbound, `API inbound ${inboundId} should exist`).toBeTruthy();
  return inbound as APIInboundSnapshot;
}

function parseSettings(inbound: APIInboundSnapshot): Record<string, unknown> {
  if (typeof inbound.settings === "string") {
    return JSON.parse(inbound.settings) as Record<string, unknown>;
  }
  return inbound.settings ?? {};
}

function findClientRow(page: Page, email: string) {
  return page.locator(".ant-table-tbody tr").filter({ hasText: email }).first();
}

async function openClients(page: Page) {
  await page.goto(appUrl("panel/clients"));
  await expect(
    page.getByRole("heading", { name: "Clients", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".ant-table")).toBeVisible();
}

function vlessSettings(email: string, id: string) {
  return {
    clients: [
      {
        id,
        flow: "",
        email,
        limitIp: 0,
        totalGB: 0,
        expiryTime: 0,
        enable: true,
        tgId: 0,
        subId: `toggle-${email}`,
        comment: "client toggle e2e",
        reset: 0,
      },
    ],
    decryption: "none",
    encryption: "none",
  };
}

function wireguardSettings(firstEmail: string, secondEmail: string) {
  const server = wireguardKeyPair();
  return {
    mtu: 1420,
    secretKey: server.privateKey,
    pubKey: server.publicKey,
    address: ["10.0.0.1/24"],
    peers: [
      {
        ...wireguardKeyPair(),
        allowedIPs: ["10.0.0.2/32"],
        keepAlive: 0,
        email: firstEmail,
        enable: true,
        subId: "toggle-peer-one",
      },
      {
        publicKey: wireguardKeyPair().publicKey,
        allowedIPs: ["10.0.0.3/32"],
        keepAlive: 0,
        email: secondEmail,
        enable: true,
      },
    ],
    noKernelTun: false,
  };
}

async function addInbound(
  page: Page,
  input: {
    remark: string;
    port: number;
    protocol: string;
    enable?: boolean;
    settings: Record<string, unknown> | string;
  },
): Promise<number> {
  const body = await postForm(page, "panel/api/inbounds/add", {
    up: 0,
    down: 0,
    total: 0,
    remark: input.remark,
    enable: input.enable ?? false,
    expiryTime: 0,
    trafficReset: "never",
    lastTrafficResetTime: 0,
    listen: "127.0.0.1",
    port: input.port,
    protocol: input.protocol,
    settings: typeof input.settings === "string" ? input.settings : JSON.stringify(input.settings),
    streamSettings: JSON.stringify(
      input.protocol === "vless"
        ? {
            network: "tcp",
            security: "none",
            tcpSettings: { header: { type: "none" } },
          }
        : {},
    ),
    sniffing: JSON.stringify({ enabled: false, destOverride: [] }),
  });
  const inbound = body.obj as { id?: number } | undefined;
  expect(inbound?.id).toBeGreaterThan(0);
  return inbound?.id as number;
}

test.describe("Clients overview client lifecycle controls", () => {
  test.skip(
    mutationDisabled,
    "Set SUPERXRAY_E2E_MUTATION=1 to run client toggle mutations",
  );
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("superxray.locale", "en-US");
    });
  });

  test("toggles a VLESS client through the real API, recovers from failure, and prevents duplicate clicks", async ({
    page,
  }) => {
    await login(page);
    const stamp = Date.now();
    const email = `e2e-toggle-vless-${stamp}@example.invalid`;
    const clientId = crypto.randomUUID();
    const remark = `e2e-toggle-vless-${stamp}`;
    let inboundId: number | undefined;

    try {
      inboundId = await addInbound(page, {
        remark,
        port: 45_000 + Math.floor(Math.random() * 1_000),
        protocol: "vless",
        settings: vlessSettings(email, clientId),
      });

      await openClients(page);
      const row = findClientRow(page, email);
      await expect(row).toBeVisible({ timeout: 15_000 });
      const stopButton = row.getByRole("button", { name: /^Stop client / });
      await expect(stopButton).toBeVisible();

      let failNext = true;
      await page.route(
        "**/panel/api/inbounds/updateClient/**",
        async (route) => {
          if (failNext) {
            failNext = false;
            await route.fulfill({
              status: 500,
              contentType: "application/json",
              body: JSON.stringify({
                success: false,
                msg: "synthetic toggle failure",
                obj: null,
              }),
            });
            return;
          }
          await route.continue();
        },
      );

      await stopButton.click();
      await expect(page.locator(".ant-alert")).toContainText(
        "synthetic toggle failure",
      );
      await expect(stopButton).toBeEnabled();
      await page.unroute("**/panel/api/inbounds/updateClient/**");

      let forwardedRequests = 0;
      await page.route(
        "**/panel/api/inbounds/updateClient/**",
        async (route) => {
          forwardedRequests += 1;
          await new Promise((resolve) => setTimeout(resolve, 700));
          await route.continue();
        },
      );
      const updateResponse = page.waitForResponse(
        (response) =>
          response.url().includes("/panel/api/inbounds/updateClient/") &&
          response.request().method() === "POST",
      );
      await stopButton.click();
      await expect(stopButton).toBeDisabled();
      await stopButton.click({ force: true }).catch(() => undefined);
      await expectJsonSuccess(await updateResponse);
      await page.unroute("**/panel/api/inbounds/updateClient/**");
      expect(forwardedRequests).toBe(1);
      await expect(
        row.getByRole("button", { name: /^Start client / }),
      ).toBeVisible();

      const stoppedInbound = await getInbound(page, inboundId);
      const stoppedClient = (
        parseSettings(stoppedInbound).clients as Array<Record<string, unknown>>
      ).find((client) => client.email === email);
      expect(stoppedClient?.enable).toBe(false);

      const startResponse = page.waitForResponse(
        (response) =>
          response.url().includes("/panel/api/inbounds/updateClient/") &&
          response.request().method() === "POST",
      );
      await row.getByRole("button", { name: /^Start client / }).click();
      await expectJsonSuccess(await startResponse);
      const restartedInbound = await getInbound(page, inboundId);
      const restartedClient = (
        parseSettings(restartedInbound).clients as Array<
          Record<string, unknown>
        >
      ).find((client) => client.email === email);
      expect(restartedClient?.enable).toBe(true);
    } finally {
      if (inboundId) {
        await postForm(page, `panel/api/inbounds/del/${inboundId}`, {});
      }
    }
  });

  test("toggles WireGuard peers and restores the first active peer without a restart", async ({
    page,
  }) => {
    await login(page);
    const stamp = Date.now();
    const firstEmail = `e2e-toggle-peer-one-${stamp}@example.invalid`;
    const secondEmail = `e2e-toggle-peer-two-${stamp}@example.invalid`;
    const remark = `e2e-toggle-wireguard-${stamp}`;
    let inboundId: number | undefined;
    const ordinaryRemark = `e2e-ordinary-${stamp}`;
    const ordinaryId = await addInbound(page, {
      remark: ordinaryRemark,
      port: await unusedLoopbackUdpPort(),
      protocol: "vless",
      settings: vlessSettings(firstEmail, crypto.randomUUID()),
    });
    const history = ["192.0.2.8"];
    await page.route("**/panel/api/inbounds/clientIps/**", (route) =>
      route.fulfill({ json: { success: true, obj: history } }),
    );
    await page.route("**/panel/api/inbounds/clearClientIps/**", (route) => {
      history.length = 0;
      return route.fulfill({ json: { success: true, obj: null } });
    });

    try {
      inboundId = await addInbound(page, {
        remark,
        port: await unusedLoopbackUdpPort(),
        protocol: "wireguard",
        enable: true,
        settings: JSON.stringify(wireguardSettings(firstEmail, secondEmail))
          .replace('"mtu":1420', '"mtu":1420,"vendor":9007199254740993'),
      });

      await page.route("**/panel/api/inbounds/onlines", (route) =>
        route.fulfill({ json: { success: true, obj: [firstEmail] } }),
      );
      await page.goto(appUrl("panel/inbounds"));
      await page.locator(".ant-table-row").filter({ hasText: remark })
        .getByRole("button", { name: "Details" }).click();
      const drawer = page.locator(".inbound-detail-drawer");
      await expect(drawer.locator(".detail-clients-table")).toBeVisible();
      await expect(drawer.getByRole("button", { name: "Clear IPs" })).toHaveCount(0);
      await expect(drawer.getByRole("button", { name: "View IPs" })).toHaveCount(0);
      const share = (email: string) => drawer.locator(".detail-clients-table tr")
        .filter({ hasText: email }).getByRole("button", { name: /Share$/ });
      await expect(share(firstEmail)).toBeEnabled();
      await expect(share(secondEmail)).toBeDisabled();
      await openClients(page);
      const sameEmail = page.locator(".client-table .ant-table-row").filter({ hasText: firstEmail });
      const firstRow = sameEmail.filter({ hasText: "wireguard" });
      const secondRow = findClientRow(page, secondEmail);
      await expect(firstRow).toBeVisible({ timeout: 15_000 });
      await expect(secondRow).toBeVisible({ timeout: 15_000 });
      await expect(firstRow.locator(".client-online")).toHaveText("No statistics");
      await expect(sameEmail.filter({ hasText: "vless" }).locator(".client-online")).toHaveText("Online");

      const cancel = page.locator(".ant-modal-confirm");
      await firstRow.getByRole("button", { name: /^Stop client / }).click();
      await cancel.getByRole("button", { name: "Cancel" }).click();
      await expect(cancel).toBeHidden();
      const unchanged = parseSettings(await getInbound(page, inboundId)).peers as Array<
        Record<string, unknown>
      >;
      expect(unchanged.find((peer) => peer.email === firstEmail)?.enable).toBe(true);
      await firstRow.getByRole("button", { name: /^Stop client / }).click();
      await confirmPeerUpdate(page, inboundId);
      await expect(
        firstRow.getByRole("button", { name: /^Start client / }),
      ).toBeVisible();
      await expect(
        secondRow.getByRole("button", { name: /^Stop client / }),
      ).toBeVisible();

      const inbound = await getInbound(page, inboundId);
      const peers = parseSettings(inbound).peers as Array<
        Record<string, unknown>
      >;
      expect(peers).toHaveLength(2);
      expect(peers.find((peer) => peer.email === firstEmail)?.enable).toBe(
        false,
      );
      expect(peers.find((peer) => peer.email === secondEmail)?.enable).toBe(
        true,
      );

      await secondRow.getByRole("button", { name: /^Stop client / }).click();
      await confirmPeerUpdate(page, inboundId);
      await expect(secondRow.getByRole("button", { name: /^Start client / })).toBeVisible();
      await firstRow.getByRole("button", { name: /^Start client / }).click();
      await confirmPeerUpdate(page, inboundId);
      await expect(firstRow.getByRole("button", { name: /^Stop client / })).toBeVisible();
      const restored = parseSettings(await getInbound(page, inboundId)).peers as Array<
        Record<string, unknown>
      >;
      expect(restored.find((peer) => peer.email === firstEmail)?.enable).toBe(true);
      const externalPeer = restored.find((peer) => peer.email === secondEmail);
      expect(externalPeer?.enable).toBe(false);
      expect(externalPeer?.privateKey).toBeUndefined();
      expect(externalPeer?.subId).toBeUndefined();
      expect((await getInbound(page, inboundId)).settings).toMatch(/"vendor":\s*9007199254740993/);

      // A gateway can lose the response after the transaction has committed.
      let writes = 0;
      await page.route(`**/panel/api/inbounds/update/${inboundId}`, async (route) => {
        writes++;
        const applied = await route.fetch();
        expect((await applied.json()).success).toBe(true);
        await route.fulfill({ status: 504, body: "" });
      });
      await firstRow.getByRole("button", { name: /^Stop client / }).click();
      await page.locator(".ant-modal-confirm:visible").getByRole("button", { name: "Confirm" }).click();
      await expect(page.getByText(/revision changed.*Xray/i)).toBeVisible();
      expect(writes).toBe(1);
      await page.goto(appUrl("panel/inbounds"));
      await page.locator(".ant-table-row").filter({ hasText: ordinaryRemark })
        .getByRole("button", { name: "Details" }).click();
      await drawer.getByRole("button", { name: /View IPs$/ }).click();
      await expect(page.getByLabel("Client IP records", { exact: true })).toHaveValue("192.0.2.8");
      expect(history).toEqual(["192.0.2.8"]);
    } finally {
      await postForm(page, `panel/api/inbounds/del/${ordinaryId}`, {});
      if (inboundId) {
        await postForm(page, `panel/api/inbounds/del/${inboundId}`, {});
      }
    }
  });

  test("WireGuard import checks a committed record after a gateway timeout", async ({ page }) => {
    await login(page);
    await page.goto(appUrl("panel/inbounds"));
    const stamp = Date.now();
    let id: number | undefined;
    let writes = 0;
    await page.route("**/panel/api/inbounds/import", async (route) => {
      writes++;
      const result = await route.fetch();
      id = (await result.json()).obj?.id;
      await route.fulfill({ status: 504, body: "" });
    });
    try {
      await page.getByRole("button", { name: "More actions" }).click();
      await page.getByRole("menuitem", { name: "Import JSON" }).click();
      const dialog = page.getByRole("dialog", { name: "Import Inbound JSON" });
      await dialog.getByLabel("Inbound import JSON").fill(JSON.stringify({
        remark: `e2e-import-${stamp}`,
        protocol: "WireGuard",
        port: await unusedLoopbackUdpPort(),
        enable: false,
        settings: JSON.stringify(wireguardSettings("test-one", "test-two")),
        streamSettings: "{}",
        sniffing: "{}",
      }));
      await dialog.getByRole("button", { name: "OK" }).click();
      await expect(dialog.getByText(/Matching inbound found.*Xray/)).toBeVisible();
      expect(writes).toBe(1);
      expect(id).toBeGreaterThan(0);
    } finally {
      if (id) await postForm(page, `panel/api/inbounds/del/${id}`, {});
    }
  });

  test("WireGuard pending save survives manual stop and one recovery", async ({ page }) => {
    test.skip(process.env.SUPERXRAY_E2E_RESTART !== "1", "Requires a disposable isolated panel");
    await login(page);
    const stamp = Date.now();
    const email = `recovery-${stamp}@example.invalid`;
    const status = async () => {
      const response = await page.request.get(appUrl("panel/api/server/status"), {
        headers: requestHeaders(page),
      });
      return (await response.json()).obj;
    };
    await expect.poll(async () => (await status())?.xray.state).toBe("running");
    const id = await addInbound(page, {
      remark: `e2e-recovery-${stamp}`,
      port: await unusedLoopbackUdpPort(),
      protocol: "wireguard",
      enable: true,
      settings: wireguardSettings(email, `second-${stamp}@example.invalid`),
    });
    let stopped = false;
    try {
      await postForm(page, "panel/api/server/stopXrayService", {});
      stopped = true;
      await openClients(page);
      await findClientRow(page, email).getByRole("button", { name: /^Stop client / }).click();
      await confirmPeerUpdate(page, id, "Confirm", "pending");
      await expect(page.getByText(/Inbound saved. Runtime sync is pending/)).toBeVisible();
      const peers = parseSettings(await getInbound(page, id)).peers as Array<Record<string, unknown>>;
      expect(peers.find((peer) => peer.email === email)?.enable).toBe(false);
      await expect.poll(async () => (await status())?.xrayRestartPending).toBe(true);
      await postForm(page, "panel/api/server/restartXrayService", {});
      stopped = false;
      await expect.poll(async () => {
        const state = await status();
        return [state?.xray.state, state?.xrayRestartPending];
      }).toEqual(["running", false]);
    } finally {
      if (stopped) await postForm(page, "panel/api/server/restartXrayService", {});
      await postForm(page, `panel/api/inbounds/del/${id}`, {});
    }
  });
});

async function expectWithinViewportWidth(locator: Locator) {
  await expect(locator).toBeVisible();
  await expect
    .poll(() =>
      locator.evaluate((element) => {
        const bounds = element.getBoundingClientRect();
        return (
          bounds.left >= -1 &&
          bounds.right <= document.documentElement.clientWidth + 1
        );
      }),
    )
    .toBe(true);
}

for (const width of [1280, 320]) {
  test(`client details controls remain accessible at ${width}px`, async ({
    page,
  }) => {
    await page.addInitScript(() => {
      if (!localStorage.getItem("superxray.locale")) {
        localStorage.setItem("superxray.locale", "en-US");
      }
    });
    await login(page);
    await page.setViewportSize({ width, height: width === 320 ? 640 : 900 });
    const email = `fixture-${"unbroken".repeat(12)}@example.invalid`;
    const credential = "a13e996a-eaa1-4119-a011-a64446c1925f";
    const subscription = "fixture-subscription-secret";
    const firstInbound = "Read-only fixture";
    const lastEmail = "final-page@example.invalid";
    const clients = Array.from({ length: 20 }, (_, index) => ({
      id: index === 0 ? credential : crypto.randomUUID(),
      email: index === 0 ? email : `fixture-${index}@example.invalid`,
      enable: true,
      subId: subscription,
    }));
    const fixtures = [
      { id: 10001, remark: firstInbound, clients },
      {
        id: 10002,
        remark: "第二入站",
        clients: [{ email: lastEmail, enable: false }],
      },
    ].map(({ id, remark, clients }) => ({
      id,
      remark,
      tag: `fixture-${id}`,
      port: id,
      protocol: "vless",
      enable: false,
      settings: JSON.stringify({ clients }),
    }));
    let listUnavailable = false;
    let onlineResponse: { success: boolean; obj: unknown; msg?: string } = {
      success: true,
      obj: [email],
    };
    await page.route("**/panel/api/inbounds/list", (route) =>
      route.fulfill({
        json: listUnavailable
          ? { success: false, msg: "Fixture list unavailable", obj: null }
          : { success: true, obj: fixtures },
      }),
    );
    await page.route("**/panel/api/inbounds/onlines", (route) =>
      route.fulfill({ json: onlineResponse }),
    );
    await page.route("**/panel/api/inbounds/lastOnline", (route) =>
      route.fulfill({ json: { success: true, obj: {} } }),
    );
    // Keep login in English and exercise the Chinese detail view on the smaller device.
    if (width === 320) {
      await page.evaluate(() =>
        localStorage.setItem("superxray.locale", "zh-CN"),
      );
    }
    await page.goto(appUrl("panel/clients"));
    const details = page.locator(".clients-page");
    if (width === 320) {
      await expect(
        details.getByRole("heading", { name: "客户端详情" }),
      ).toBeVisible();
    }
    const filters = details.getByRole("search");
    const search = filters.getByRole("textbox");
    const select = filters.getByRole("combobox");
    const refresh = details.getByRole("button", {
      name: /Refresh client list|刷新客户端列表/,
    });
    const first = findClientRow(page, email);
    const onlineCount = details
      .locator(".status-tile")
      .filter({ has: page.getByText(/^(Online|在线)$/) })
      .locator("strong");
    await expect(onlineCount).toHaveText("1");
    await expect(first.locator(".client-online")).toHaveText(/^(Online|在线)$/);
    const open = first.getByRole("button", { name: /Details|详\s*情/ });
    const toggle = first.getByRole("button", {
      name: /Stop client|停止客户端/,
    });
    await expectWithinViewportWidth(search);
    await expectWithinViewportWidth(select);
    await expectWithinViewportWidth(refresh);
    await expectWithinViewportWidth(open);
    await expectWithinViewportWidth(toggle);
    await expect(toggle).toBeEnabled();
    await open.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText(email);
    await expect(dialog).toContainText(firstInbound);
    await expect(dialog).not.toContainText(credential);
    await expect(dialog).not.toContainText(subscription);
    await expectWithinViewportWidth(dialog);
    await expect(dialog.locator(":focus")).toHaveCount(1);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(open).toBeFocused();
    await open.click();
    await dialog
      .getByRole("button", { name: /close|关\s*闭/i })
      .first()
      .click();
    await expect(dialog).toBeHidden();

    await search.fill("no-such-client-in-this-fixture");
    await expect(
      details.getByText(/No clients match|没有符合筛选条件/),
    ).toBeVisible();
    const clear = filters.getByRole("button", {
      name: /Clear filters|清除筛选/,
    });
    await expectWithinViewportWidth(clear);
    await clear.click();
    await expect(search).toHaveValue("");
    await details.locator(".ant-pagination-item-2").click();
    const last = findClientRow(page, lastEmail);
    await expect(last).toBeVisible();
    await expect(
      last.getByRole("button", { name: /Start client|启动客户端/ }),
    ).toBeDisabled();
    await filters.locator(".ant-select-selector").click();
    await page
      .locator(".ant-select-dropdown:visible .ant-select-item-option")
      .getByText(firstInbound)
      .click();
    await expect(open).toBeVisible();
    await expect(last).toHaveCount(0);
    await clear.click();
    onlineResponse =
      width === 320
        ? { success: true, obj: { unexpected: true } }
        : { success: false, msg: "Fixture status unavailable", obj: null };
    await refresh.click();
    await expect(first.locator(".client-online")).toHaveText(/Unknown|未知/i);
    await expect(onlineCount).toHaveText("—");
    await expect(toggle).toBeEnabled();
    listUnavailable = true;
    await refresh.click();
    await expect(details.getByRole("alert")).toContainText(
      "Fixture list unavailable",
    );
    await expect(toggle).toBeDisabled();
    await open.click();
    await expect(dialog).toContainText(email);
    await expect(dialog.locator(":focus")).toHaveCount(1);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    listUnavailable = false;
    onlineResponse = { success: true, obj: [] };
    await refresh.click();
    await expect(toggle).toBeEnabled();
    await expect(first.locator(".client-online")).toHaveText(/Offline|离线/i);
    await expect(onlineCount).toHaveText("0");
  });
}
