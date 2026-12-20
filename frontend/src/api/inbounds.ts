import { legacyEndpoints } from './endpoints';
import { getJson, postForm, type ApiRequestOptions } from './request';
import { getServerStatus } from './server';

import { getStoredLocale, translate } from '@/i18n/messages';
import type { Inbound, InboundClientForm, InboundForm } from '@/types/inbound';

export interface CopyInboundClientsForm {
  sourceInboundId: number;
  clientEmails: string[];
  flow?: string;
}

export interface CopyInboundClientsResult {
  added?: string[];
  errors?: string[];
}

export function listInbounds(options?: ApiRequestOptions): Promise<Inbound[]> {
  return getJson<Inbound[]>(legacyEndpoints.inbounds.list, options);
}

// Preflight, serialized writes and two runtime RPCs can exceed the normal
// request budget. A lost response never authorizes replaying the mutation.
function inboundWrite(target: Partial<Inbound>) {
  return {
    timeout: 60_000,
    async readBack() {
      const quiet = { notifyOnError: false };
      const [list, status] = await Promise.allSettled([
        listInbounds(quiet),
        getServerStatus(quiet),
      ]);
      const rows = list.status === 'fulfilled' && Array.isArray(list.value) ? list.value : null;
      const found = rows?.find((item) =>
        target.id
          ? item.id === target.id
          : item.port === target.port &&
            item.protocol.toLowerCase() === target.protocol?.toLowerCase() &&
            (item.listen ?? '') === (target.listen ?? ''),
      );
      const locale = getStoredLocale();
      const revision =
        !rows || (!target.id && !target.port)
          ? 'status.revisionUnknown'
          : !found
            ? 'status.inboundAbsent'
            : !target.revision || !found.revision
              ? 'status.inboundFound'
              : target.revision === found.revision
                ? 'status.revisionUnchanged'
                : 'status.revisionChanged';
      const pending = status.status === 'fulfilled' ? status.value?.xrayRestartPending : undefined;
      const runtime =
        pending === undefined
          ? 'status.pendingUnknown'
          : pending
            ? 'status.xrayPending'
            : 'status.noRestartPending';
      return [
        translate('status.writeUnknown', locale),
        translate(revision, locale),
        translate(runtime, locale),
      ].join(' ');
    },
  };
}

export function addInbound(data: InboundForm, options?: ApiRequestOptions): Promise<Inbound> {
  return postForm<Inbound>(
    legacyEndpoints.inbounds.add,
    inboundToForm(data),
    options,
    inboundWrite({ ...data, id: undefined }),
  );
}

export function updateInbound(
  id: number,
  data: InboundForm,
  options?: ApiRequestOptions,
): Promise<Inbound> {
  return postForm<Inbound>(
    legacyEndpoints.inbounds.update(id),
    inboundToForm(data),
    options,
    inboundWrite({ id, revision: data.revision }),
  );
}

export function setInboundEnabled(
  inbound: Pick<Inbound, 'id' | 'revision'>,
  enable: boolean,
  options?: ApiRequestOptions,
): Promise<Inbound> {
  return postForm<Inbound>(
    legacyEndpoints.inbounds.update(inbound.id),
    { enableOnly: true, enable, revision: inbound.revision },
    options,
    inboundWrite(inbound),
  );
}

export function deleteInbound(id: number, options?: ApiRequestOptions): Promise<number> {
  return postForm<number>(legacyEndpoints.inbounds.delete(id), {}, options, inboundWrite({ id }));
}

export function importInbound(data: string, options?: ApiRequestOptions): Promise<Inbound> {
  const { port, listen, protocol } = JSON.parse(data) as Partial<Inbound>;
  return postForm<Inbound>(
    legacyEndpoints.inbounds.import,
    { data },
    options,
    inboundWrite({ port, listen, protocol }),
  );
}

export function addInboundClient(
  data: InboundClientForm,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(
    legacyEndpoints.inbounds.addClient,
    {
      id: data.id,
      settings: data.settings,
    },
    options,
  );
}

export function copyInboundClients(
  targetInboundId: number,
  data: CopyInboundClientsForm,
  options?: ApiRequestOptions,
): Promise<CopyInboundClientsResult> {
  return postForm<CopyInboundClientsResult>(
    legacyEndpoints.inbounds.copyClients(targetInboundId),
    {
      sourceInboundId: data.sourceInboundId,
      clientEmails: data.clientEmails,
      flow: data.flow || '',
    },
    options,
  );
}

export function updateInboundClient(
  clientId: string,
  data: InboundClientForm,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(
    legacyEndpoints.inbounds.updateClient(clientId),
    {
      id: data.id,
      revision: data.revision,
      settings: data.settings,
    },
    options,
  );
}

export function deleteInboundClient(
  id: number,
  clientId: string,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.deleteClient(id, clientId), {}, options);
}

export function resetInboundClientTraffic(
  id: number,
  email: string,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.resetClientTraffic(id, email), {}, options);
}

export function resetInboundTraffic(id: number, options?: ApiRequestOptions): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.resetTraffic(id), {}, options);
}

export function resetAllInboundTraffics(options?: ApiRequestOptions): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.resetAllTraffics, {}, options);
}

export function resetAllInboundClientTraffics(
  id: number,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.resetAllClientTraffics(id), {}, options);
}

export function deleteDepletedInboundClients(
  id: number,
  options?: ApiRequestOptions,
): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.deleteDepletedClients(id), {}, options);
}

export function getOnlineClients(options?: ApiRequestOptions): Promise<string[]> {
  return postForm<string[]>(legacyEndpoints.inbounds.onlines, {}, options);
}

export function getClientsLastOnline(options?: ApiRequestOptions): Promise<Record<string, number>> {
  return postForm<Record<string, number>>(legacyEndpoints.inbounds.lastOnline, {}, options);
}

export function getClientIps(
  email: string,
  options?: ApiRequestOptions,
): Promise<string | string[]> {
  return postForm<string | string[]>(legacyEndpoints.inbounds.clientIps(email), {}, options);
}

export function clearClientIps(email: string, options?: ApiRequestOptions): Promise<void> {
  return postForm<void>(legacyEndpoints.inbounds.clearClientIps(email), {}, options);
}

function inboundToForm(data: InboundForm) {
  return {
    id: data.id,
    revision: data.revision,
    total: data.total,
    remark: data.remark,
    enable: data.enable,
    expiryTime: data.expiryTime,
    trafficReset: data.trafficReset,
    listen: data.listen,
    port: data.port,
    protocol: data.protocol,
    settings: data.settings,
    streamSettings: data.streamSettings,
    tag: data.tag,
    sniffing: data.sniffing,
  };
}
