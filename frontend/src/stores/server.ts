import { defineStore } from 'pinia';

import { getApiErrorMessage } from '@/api/request';
import { checkPanelUpdate as fetchPanelUpdate, getServerStatus } from '@/api/server';
import { openPanelWebSocket, type PanelWebSocketMessage } from '@/api/websocket';
import type { PanelUpdateInfo, ServerStatus } from '@/types/server';
import { hasInjectedRuntimeConfig } from '@/types/runtime';

export const useServerStore = defineStore('server', {
  state: () => ({
    loadingStatus: false,
    status: null as ServerStatus | null,
    statusError: '',
    panelUpdate: null as PanelUpdateInfo | null,
    panelUpdateLoading: false,
    panelUpdateFetchedAt: 0,
    websocket: null as WebSocket | null,
    realtimeClients: 0,
    reconnectAttempts: 0,
    reconnectTimer: null as ReturnType<typeof setTimeout> | null,
    shouldReconnect: false,
  }),
  actions: {
    async refreshStatus() {
      if (!hasInjectedRuntimeConfig()) {
        return;
      }

      this.loadingStatus = true;
      this.statusError = '';
      try {
        this.status = await getServerStatus({ notifyOnError: false });
      } catch (error) {
        this.statusError = getApiErrorMessage(error);
      } finally {
        this.loadingStatus = false;
      }
    },
    async refreshPanelUpdate(force = false) {
      if (!hasInjectedRuntimeConfig() || this.panelUpdateLoading) {
        return;
      }
      if (!force && Date.now() - this.panelUpdateFetchedAt < 60_000) {
        return;
      }

      this.panelUpdateLoading = true;
      try {
        this.panelUpdate = await fetchPanelUpdate({ notifyOnError: false });
      } catch {
        this.panelUpdate = null;
      } finally {
        this.panelUpdateFetchedAt = Date.now();
        this.panelUpdateLoading = false;
      }
    },
    connectRealtime() {
      if (!hasInjectedRuntimeConfig()) {
        return;
      }
      this.realtimeClients += 1;
      this.shouldReconnect = true;
      if (this.websocket || this.reconnectTimer) {
        return;
      }

      this.openRealtimeSocket();
    },
    openRealtimeSocket() {
      if (!this.shouldReconnect || this.websocket || !hasInjectedRuntimeConfig()) {
        return;
      }

      const socket = openPanelWebSocket(
        (message) => {
          this.reconnectAttempts = 0;
          this.handleRealtimeMessage(message);
        },
        () => {
          if (this.websocket === socket) {
            this.websocket = null;
          }
          if (this.shouldReconnect) {
            this.scheduleReconnect();
          }
        },
      );
      if (socket) {
        socket.addEventListener('open', () => {
          this.reconnectAttempts = 0;
        });
        this.websocket = socket;
      }
    },
    scheduleReconnect() {
      if (!this.shouldReconnect || this.reconnectTimer) {
        return;
      }
      const delayMs = Math.min(30_000, 1_000 * 2 ** Math.min(this.reconnectAttempts, 5));
      this.reconnectAttempts += 1;
      this.reconnectTimer = setTimeout(() => {
        this.reconnectTimer = null;
        this.openRealtimeSocket();
      }, delayMs);
    },
    disconnectRealtime() {
      this.realtimeClients = Math.max(0, this.realtimeClients - 1);
      if (this.realtimeClients > 0) {
        return;
      }
      this.shouldReconnect = false;
      this.reconnectAttempts = 0;
      if (this.reconnectTimer) {
        clearTimeout(this.reconnectTimer);
        this.reconnectTimer = null;
      }
      if (this.websocket) {
        this.websocket.close();
        this.websocket = null;
      }
    },
    handleRealtimeMessage(message: PanelWebSocketMessage) {
      if (message.type === 'status') {
        this.status = message.payload as ServerStatus;
        return;
      }

      if (message.type === 'xray_state' && this.status) {
        const payload = message.payload as Partial<ServerStatus['xray']>;
        this.status.xray = {
          ...this.status.xray,
          state: payload.state || this.status.xray.state,
          errorMsg: payload.errorMsg || '',
        };
        return;
      }

      if (message.type === 'invalidate') {
        void this.refreshStatus();
      }
    },
  },
});
