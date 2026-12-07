import assert from 'node:assert/strict';
import test from 'node:test';

import { translateDomText } from '../src/i18n/messages.ts';
import { buildInboundShareLinks } from '../src/utils/inboundCompat.ts';
import { applyDnsPolicyForm, getReverseRows } from '../src/utils/xrayCompat.ts';
import { generateProtocolToolCombo } from '../src/utils/xrayProtocolTools.ts';

test('buildInboundShareLinks brackets IPv6 hosts for URL protocols and emits transport params', () => {
  const wgLinks = buildInboundShareLinks({
    protocol: 'wireguard',
    remark: 'wg-v6',
    listen: '2001:db8::1',
    port: 51820,
    settings: JSON.stringify({
      secretKey: 'fixture-secret',
      pubKey: 'fixture-pubkey',
      mtu: 1420,
      peers: [
        {
          email: 'peer-1',
          privateKey: 'peer-priv',
          publicKey: 'peer-pub',
          allowedIPs: ['10.0.0.2/32'],
          enable: true,
        },
      ],
    }),
    streamSettings: '{}',
  } as never);

  assert.equal(wgLinks.length, 1);
  assert.match(wgLinks[0], /^wireguard:\/\/[^@]+@\[2001:db8::1\]:51820\?/);

  const vlessWsLinks = buildInboundShareLinks({
    protocol: 'vless',
    remark: 'ws-v6',
    listen: '2001:db8::2',
    port: 443,
    settings: JSON.stringify({
      encryption: 'none',
      clients: [{ id: '11111111-1111-4111-8111-111111111111', email: 'alice' }],
    }),
    streamSettings: JSON.stringify({
      network: 'ws',
      security: 'tls',
      wsSettings: { path: '/ws-path', host: 'cdn.example.com' },
      tlsSettings: { serverName: 'cdn.example.com' },
    }),
  } as never);

  assert.equal(vlessWsLinks.length, 1);
  const parsedVless = new URL(vlessWsLinks[0]);
  assert.equal(parsedVless.hostname, '[2001:db8::2]');
  assert.equal(parsedVless.searchParams.get('path'), '/ws-path');
  assert.equal(parsedVless.searchParams.get('host'), 'cdn.example.com');

  const vmessGrpcLinks = buildInboundShareLinks({
    protocol: 'vmess',
    remark: 'vmess-grpc',
    listen: '2001:db8::3',
    port: 8443,
    settings: JSON.stringify({
      clients: [{ id: '11111111-1111-4111-8111-111111111111', email: 'bob' }],
    }),
    streamSettings: JSON.stringify({
      network: 'grpc',
      security: 'tls',
      grpcSettings: { serviceName: 'grpc.svc', authority: 'auth.example', multiMode: true },
    }),
  } as never);

  assert.equal(vmessGrpcLinks.length, 1);
  const vmessPayload = JSON.parse(
    Buffer.from(vmessGrpcLinks[0].slice('vmess://'.length), 'base64').toString('utf8'),
  );
  assert.equal(vmessPayload.add, '2001:db8::3');
  assert.equal(vmessPayload.net, 'grpc');
  assert.equal(vmessPayload.type, 'multi');
  assert.equal(vmessPayload.path, 'grpc.svc');
  assert.equal(vmessPayload.host, 'auth.example');
});

test('xrayCompat getReverseRows uses unique keys and applyDnsPolicyForm clears emptied strings', () => {
  const rows = getReverseRows({
    reverse: {
      bridges: [
        { tag: 'b0', domain: 'b0.example' },
        { tag: 'b1', domain: 'b1.example' },
      ],
      portals: [
        { tag: 'p0', domain: 'p0.example' },
        { tag: 'p1', domain: 'p1.example' },
      ],
    },
    routing: { rules: [] },
  });

  const keys = rows.map((row) => row.key);
  assert.deepEqual(keys, [0, 1, 2, 3]);

  const cleared = applyDnsPolicyForm(
    {
      dns: {
        tag: 'old-dns',
        clientIp: '1.1.1.1',
        servers: ['1.1.1.1'],
      },
    },
    {
      enableDNS: true,
      dnsTag: '',
      dnsClientIp: '',
      dnsStrategy: 'UseIPv4',
      dnsDisableCache: false,
      dnsDisableFallback: false,
      dnsDisableFallbackIfMatch: false,
      dnsEnableParallelQuery: false,
      dnsUseSystemHosts: false,
    },
  );
  const dns = cleared.dns as Record<string, unknown>;
  assert.equal(Object.hasOwn(dns, 'tag'), false);
  assert.equal(Object.hasOwn(dns, 'clientIp'), false);
});

test('vless-xhttp-reality omits vision flow and preserves host parameter', () => {
  const result = generateProtocolToolCombo({
    combo: 'vless-xhttp-reality',
    server: '2001:db8::10',
    port: 443,
    sni: 'www.example.com',
    host: 'xhttp.example.com',
    path: '/xhttp-edge',
  });

  const outbound = JSON.parse(result.clientOutbound || '{}');
  assert.equal(outbound.settings.vnext[0].users[0].flow, '');

  const shareUrl = new URL(result.shareLink || '');
  assert.equal(shareUrl.hostname, '[2001:db8::10]');
  assert.equal(shareUrl.searchParams.has('flow'), false);
  assert.equal(shareUrl.searchParams.get('host'), 'xhttp.example.com');
  assert.equal(shareUrl.searchParams.get('path'), '/xhttp-edge');
});

test('i18n keeps Log line count distinct from Log source and Panel log level', () => {
  assert.equal(translateDomText('Log line count', 'zh-CN'), '日志行数');
  assert.equal(translateDomText('Log source', 'zh-CN'), '日志来源');
  assert.equal(translateDomText('Panel log level', 'zh-CN'), '面板日志级别');
});
