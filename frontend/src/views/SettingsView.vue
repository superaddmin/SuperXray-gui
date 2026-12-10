<template>
  <section class="page-stack settings-page">
    <PageHeader
      eyebrow="Panel"
      title="Settings"
      description="Manage panel security, subscription endpoints, backups, and legacy-compatible settings."
    >
      <ASpace wrap>
        <AButton :loading="loading" @click="loadSettings">
          <template #icon><ReloadOutlined /></template>
          Refresh
        </AButton>
        <AButton :disabled="!settingsChanged" @click="resetForm">
          <template #icon><UndoOutlined /></template>
          Reset
        </AButton>
        <AButton :loading="saving" :disabled="!settingsLoaded" type="primary" @click="confirmSave">
          <template #icon><SaveOutlined /></template>
          Save
        </AButton>
      </ASpace>
    </PageHeader>

    <AAlert v-if="error" banner type="warning" :message="error" />

    <ACard class="work-panel" :bordered="false">
      <ATabs v-model:active-key="activeTab">
        <ATabPane key="panel" tab="Panel">
          <AForm layout="vertical">
            <FormSection eyebrow="Panel" title="Web Endpoint">
              <div class="form-grid">
                <AFormItem label="Web Listen">
                  <AInput
                    v-model:value="settings.webListen"
                    aria-label="Web listen address"
                    placeholder="0.0.0.0"
                  />
                </AFormItem>
                <AFormItem label="Web Domain">
                  <AInput v-model:value="settings.webDomain" aria-label="Web domain" />
                </AFormItem>
                <AFormItem label="Web Port">
                  <AInputNumber
                    v-model:value="settings.webPort"
                    aria-label="Web port"
                    class="full-width"
                    :min="1"
                    :max="65535"
                  />
                </AFormItem>
                <AFormItem label="Base Path">
                  <AInput v-model:value="settings.webBasePath" aria-label="Base path" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Panel" title="TLS Files">
              <div class="form-grid">
                <AFormItem label="Certificate File">
                  <AInput v-model:value="settings.webCertFile" aria-label="Certificate file" />
                </AFormItem>
                <AFormItem label="Key File">
                  <AInput v-model:value="settings.webKeyFile" aria-label="Key file" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection
              eyebrow="Panel"
              title="Panel Outbound Proxy"
              description="Optional proxy for panel-owned outbound requests. SOCKS5 uses local DNS; SOCKS5H (Remote DNS) resolves through the proxy. Leave the address blank for direct connections."
            >
              <div class="form-grid">
                <AFormItem label="Proxy Type">
                  <ASelect
                    v-model:value="panelProxyScheme"
                    aria-label="Panel outbound proxy type"
                    :options="panelProxySchemeOptions"
                    @change="updatePanelProxyScheme(panelProxyScheme)"
                  />
                </AFormItem>
                <AFormItem label="Proxy Address">
                  <AInput
                    v-model:value="panelProxyAddress"
                    aria-label="Panel outbound proxy address"
                    placeholder="user:password@127.0.0.1:1080"
                  />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Panel" title="Session and Display">
              <div class="form-grid">
                <AFormItem label="Session Max Age">
                  <AInputNumber
                    v-model:value="settings.sessionMaxAge"
                    aria-label="Session max age"
                    class="full-width"
                    :min="1"
                  />
                </AFormItem>
                <AFormItem label="Page Size">
                  <AInputNumber
                    v-model:value="settings.pageSize"
                    aria-label="Page size"
                    class="full-width"
                    :min="1"
                  />
                </AFormItem>
                <AFormItem label="Datepicker">
                  <ASelect
                    v-model:value="settings.datepicker"
                    aria-label="Datepicker mode"
                    :options="datepickerOptions"
                  />
                </AFormItem>
                <AFormItem label="Time Location">
                  <AInput v-model:value="settings.timeLocation" aria-label="Time location" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Panel" title="Thresholds and Naming">
              <div class="form-grid">
                <AFormItem label="Expire Diff">
                  <AInputNumber
                    v-model:value="settings.expireDiff"
                    aria-label="Expire diff"
                    class="full-width"
                    :min="0"
                  />
                </AFormItem>
                <AFormItem label="Traffic Diff">
                  <AInputNumber
                    v-model:value="settings.trafficDiff"
                    aria-label="Traffic diff"
                    class="full-width"
                    :min="0"
                  />
                </AFormItem>
                <AFormItem label="Remark Model">
                  <AInput v-model:value="settings.remarkModel" aria-label="Remark model" />
                </AFormItem>
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="security" tab="Security">
          <AForm layout="vertical">
            <FormSection
              eyebrow="Security"
              title="Two Factor"
              description="Saved secrets are hidden. Enter the current authenticator code to replace or disable it; use a code from the new authenticator when enabling for the first time."
            >
              <template #actions>
                <AButton @click="generateTwoFactorToken">
                  <template #icon><KeyOutlined /></template>
                  Generate Token
                </AButton>
                <AButton danger @click="disableTwoFactor">Disable Two Factor</AButton>
              </template>
              <div class="settings-token-grid">
                <AFormItem label="Two Factor">
                  <ASwitch v-model:checked="settings.twoFactorEnable" />
                </AFormItem>
                <AFormItem
                  label="New Two Factor Token"
                  help="Leave blank to keep the saved secret."
                >
                  <AInput
                    v-model:value="settings.twoFactorToken"
                    type="password"
                    autocomplete="off"
                  />
                </AFormItem>
                <AFormItem
                  v-if="requiresTwoFactorCode"
                  :label="
                    loadedSettings?.twoFactorEnable
                      ? 'Current Authenticator Code'
                      : 'New Authenticator Code'
                  "
                >
                  <AInput
                    v-model:value="twoFactorCode"
                    aria-label="Two-factor confirmation code"
                    inputmode="numeric"
                    autocomplete="one-time-code"
                    :maxlength="6"
                  />
                </AFormItem>
                <AFormItem label="Setup URI">
                  <textarea
                    aria-label="Two-factor setup URI"
                    class="json-editor compact-json-editor"
                    readonly
                    :value="twoFactorSetupUri"
                  />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Security" title="Credentials">
              <template #actions>
                <AButton :loading="updatingCredentials" danger @click="confirmUpdateCredentials">
                  Update
                </AButton>
              </template>
              <div class="form-grid">
                <AFormItem label="Current Username">
                  <AInput v-model:value="credentials.oldUsername" autocomplete="username" />
                </AFormItem>
                <AFormItem label="Current Password">
                  <AInput
                    v-model:value="credentials.oldPassword"
                    autocomplete="current-password"
                    type="password"
                  />
                </AFormItem>
                <AFormItem label="New Username">
                  <AInput v-model:value="credentials.newUsername" autocomplete="username" />
                </AFormItem>
                <AFormItem label="New Password">
                  <AInput
                    v-model:value="credentials.newPassword"
                    autocomplete="new-password"
                    type="password"
                  />
                </AFormItem>
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="subscription" tab="Subscription">
          <div class="panel-header">
            <div>
              <p class="page-eyebrow">Subscription</p>
              <h2>Endpoints</h2>
            </div>
            <AButton :loading="loadingDefaults" @click="applySubscriptionDefaults">
              Fill Defaults
            </AButton>
          </div>
          <AForm layout="vertical">
            <FormSection
              eyebrow="Subscription"
              title="Feature Flags"
              description="After saving Clash Full Template, refresh the client subscription. Restart the panel after changing the listener, a subscription path, or the enabled formats."
            >
              <div class="settings-switch-row">
                <ACheckbox v-model:checked="settings.subEnable">URI</ACheckbox>
                <ACheckbox v-model:checked="settings.subJsonEnable">JSON</ACheckbox>
                <ACheckbox v-model:checked="settings.subClashEnable">Clash/Mihomo</ACheckbox>
                <ACheckbox
                  v-model:checked="settings.subClashFullTemplateEnable"
                  title="Mihomo 1.19+: add DNS, sniffer and AgentRoute rule providers. Keep off for Stash."
                >
                  Clash Full Template
                </ACheckbox>
                <ACheckbox v-model:checked="settings.subEncrypt">Encrypted</ACheckbox>
                <ACheckbox v-model:checked="settings.subShowInfo">Show Info</ACheckbox>
                <ACheckbox v-model:checked="settings.subEnableRouting">Routing</ACheckbox>
              </div>
            </FormSection>

            <FormSection eyebrow="Subscription" title="Server Endpoint">
              <div class="form-grid">
                <AFormItem label="Title">
                  <AInput v-model:value="settings.subTitle" />
                </AFormItem>
                <AFormItem label="Updates">
                  <AInputNumber v-model:value="settings.subUpdates" class="full-width" :min="1" />
                </AFormItem>
                <AFormItem label="Listen">
                  <AInput v-model:value="settings.subListen" />
                </AFormItem>
                <AFormItem label="Port">
                  <AInputNumber
                    v-model:value="settings.subPort"
                    class="full-width"
                    :min="1"
                    :max="65535"
                  />
                </AFormItem>
                <AFormItem label="Domain">
                  <AInput v-model:value="settings.subDomain" />
                </AFormItem>
                <AFormItem label="Path">
                  <AInput v-model:value="settings.subPath" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Subscription" title="Public URIs">
              <div class="form-grid">
                <AFormItem label="URI">
                  <AInput v-model:value="settings.subURI" />
                </AFormItem>
                <AFormItem label="JSON Path">
                  <AInput v-model:value="settings.subJsonPath" />
                </AFormItem>
                <AFormItem label="JSON URI">
                  <AInput v-model:value="settings.subJsonURI" />
                </AFormItem>
                <AFormItem label="Clash Path">
                  <AInput v-model:value="settings.subClashPath" />
                </AFormItem>
                <AFormItem label="Clash URI">
                  <AInput v-model:value="settings.subClashURI" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Subscription" title="Metadata and TLS">
              <div class="form-grid">
                <AFormItem label="Support URL">
                  <AInput v-model:value="settings.subSupportUrl" />
                </AFormItem>
                <AFormItem label="Profile URL">
                  <AInput v-model:value="settings.subProfileUrl" />
                </AFormItem>
                <AFormItem label="Certificate File">
                  <AInput v-model:value="settings.subCertFile" />
                </AFormItem>
                <AFormItem label="Key File">
                  <AInput v-model:value="settings.subKeyFile" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Subscription" title="External Traffic">
              <div class="form-grid">
                <AFormItem label="External Traffic Inform">
                  <ASwitch v-model:checked="settings.externalTrafficInformEnable" />
                </AFormItem>
                <AFormItem label="External Traffic URI">
                  <AInput v-model:value="settings.externalTrafficInformURI" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Subscription" title="Public Links">
              <template #actions>
                <AButton @click="copySubscriptionLinks">
                  <template #icon><CopyOutlined /></template>
                  Copy Links
                </AButton>
              </template>
              <textarea
                aria-label="Subscription public links"
                class="json-editor compact-json-editor"
                readonly
                :value="subscriptionPublicLinkText"
              />
              <ASpace class="public-link-actions" wrap>
                <AButton :disabled="!settings.subURI" @click="openPublicLink(settings.subURI)">
                  Open URI
                </AButton>
                <AButton
                  :disabled="!settings.subJsonURI"
                  @click="openPublicLink(settings.subJsonURI)"
                >
                  Open JSON
                </AButton>
                <AButton
                  :disabled="!settings.subClashURI"
                  @click="openPublicLink(settings.subClashURI)"
                >
                  Open Clash
                </AButton>
              </ASpace>
            </FormSection>

            <FormSection
              eyebrow="Subscription"
              title="Recommended Client Links"
              description="Generate target-aware links for desktop, mobile, headless and WireGuard clients."
            >
              <template #actions>
                <AButton
                  :disabled="recommendedSubscriptionLinks.length === 0"
                  @click="copyRecommendedLinks"
                >
                  <template #icon><CopyOutlined /></template>
                  Copy Recommended
                </AButton>
              </template>
              <div class="client-link-grid">
                <div
                  v-for="link in recommendedSubscriptionLinks"
                  :key="link.target"
                  class="client-link-card"
                >
                  <div class="client-link-title-row">
                    <div>
                      <strong>{{ link.client }}</strong>
                      <p class="muted-text">{{ link.platform }}</p>
                    </div>
                    <span class="client-link-format">{{ link.format }}</span>
                  </div>
                  <AInput :value="link.url" readonly />
                  <ASpace class="client-link-actions" wrap>
                    <AButton size="small" @click="copyRecommendedLink(link.url)">Copy</AButton>
                    <AButton size="small" @click="openPublicLink(link.url)">Open</AButton>
                  </ASpace>
                </div>
              </div>
              <AAlert
                v-if="recommendedSubscriptionLinks.length === 0"
                class="mt-16"
                message="No URI subscription endpoint is configured yet. Use Fill Defaults first."
                show-icon
                type="info"
              />
            </FormSection>

            <FormSection eyebrow="Subscription" title="Announce and Routing">
              <div class="form-json-stack">
                <AFormItem label="Announce">
                  <textarea
                    v-model="settings.subAnnounce"
                    class="json-editor compact-json-editor"
                  />
                </AFormItem>
                <AFormItem label="Routing Rules">
                  <textarea
                    v-model="settings.subRoutingRules"
                    class="json-editor compact-json-editor"
                  />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection
              eyebrow="Subscription"
              title="AI Anti-Leak Policy"
              description="Control multi-platform AI routing, DNS decoupling, and residential node tiering for Clash/Mihomo subscriptions. Changes apply live without restarting the panel."
            >
              <div class="form-grid">
                <AFormItem label="AI Policy Mode">
                  <ASelect
                    v-model:value="settings.subClashAiPolicyMode"
                    aria-label="Clash AI policy mode"
                    :options="clashAiPolicyModeOptions"
                  />
                </AFormItem>
                <AFormItem label="AI Group Strategy">
                  <ASelect
                    v-model:value="settings.subClashAiGroupType"
                    aria-label="Clash AI group strategy"
                    :options="clashAiGroupTypeOptions"
                  />
                </AFormItem>
                <AFormItem label="Pinned Rule Provider Base">
                  <AInput
                    v-model:value="settings.subClashRuleProviderBase"
                    placeholder="https://raw.githubusercontent.com/ryuu-restart/agent-route/release/mihomo/"
                  />
                </AFormItem>
              </div>
              <div class="settings-switch-row">
                <ACheckbox v-model:checked="settings.subClashAiResidentialOnly">
                  Residential / Clean Nodes Only (Fail-Safe)
                </ACheckbox>
                <ACheckbox v-model:checked="settings.subClashAiBlockQuic">
                  Block QUIC (UDP 443) for AI Domains
                </ACheckbox>
                <ACheckbox v-model:checked="settings.subClashDnsFollowAiGroup">
                  Decouple AI DNS Queries via AI-DNS
                </ACheckbox>
              </div>
              <div class="form-json-stack">
                <AFormItem label="Extra AI Anti-Leak Rules">
                  <textarea
                    v-model="settings.subClashAiExtraRules"
                    class="json-editor compact-json-editor"
                    placeholder="claude:DOMAIN-SUFFIX,poe.com&#10;openai:DOMAIN,api.openai.com"
                  />
                </AFormItem>
                <AAlert
                  message="Format each line as <platform>:<DOMAIN|DOMAIN-SUFFIX>,<domain> (platforms: claude, openai, gemini, antigravity). Shared root domains (such as google.com or googleapis.com) are rejected. DNS decoupling and QUIC blocking require Clash Full Template."
                  show-icon
                  type="info"
                />
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="formats" tab="Formats">
          <AAlert
            v-if="jsonWarnings.length"
            class="mb-12"
            type="warning"
            :message="jsonWarnings.join(' | ')"
          />
          <AForm layout="vertical">
            <FormSection eyebrow="Formats" title="JSON Formats">
              <div class="form-json-stack">
                <AFormItem label="JSON Fragment">
                  <textarea
                    v-model="settings.subJsonFragment"
                    class="json-editor modal-json-editor"
                  />
                </AFormItem>
                <AFormItem label="JSON Noises">
                  <textarea
                    v-model="settings.subJsonNoises"
                    class="json-editor modal-json-editor"
                  />
                </AFormItem>
                <AFormItem label="JSON Mux">
                  <textarea v-model="settings.subJsonMux" class="json-editor modal-json-editor" />
                </AFormItem>
                <AFormItem label="JSON Rules">
                  <textarea v-model="settings.subJsonRules" class="json-editor modal-json-editor" />
                </AFormItem>
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="telegram" tab="Telegram">
          <AForm layout="vertical">
            <FormSection eyebrow="Telegram" title="Bot Flags">
              <div class="settings-switch-row">
                <ACheckbox v-model:checked="settings.tgBotEnable">Enabled</ACheckbox>
                <ACheckbox v-model:checked="settings.tgBotBackup">Backup</ACheckbox>
                <ACheckbox v-model:checked="settings.tgBotLoginNotify">Login Notify</ACheckbox>
              </div>
            </FormSection>

            <FormSection eyebrow="Telegram" title="Bot Connection">
              <div class="form-grid">
                <AFormItem label="Bot Token">
                  <AInput v-model:value="settings.tgBotToken" type="password" />
                </AFormItem>
                <AFormItem label="Chat ID">
                  <AInput v-model:value="settings.tgBotChatId" />
                </AFormItem>
                <AFormItem label="Proxy">
                  <AInput v-model:value="settings.tgBotProxy" />
                </AFormItem>
                <AFormItem label="API Server">
                  <AInput v-model:value="settings.tgBotAPIServer" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="Telegram" title="Runtime Rules">
              <div class="form-grid">
                <AFormItem label="Runtime">
                  <AInput v-model:value="settings.tgRunTime" />
                </AFormItem>
                <AFormItem label="CPU Threshold">
                  <AInputNumber v-model:value="settings.tgCpu" class="full-width" :min="0" />
                </AFormItem>
                <AFormItem label="Language">
                  <AInput v-model:value="settings.tgLang" />
                </AFormItem>
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="ldap" tab="LDAP">
          <AForm layout="vertical">
            <FormSection eyebrow="LDAP" title="LDAP Flags">
              <div class="settings-switch-row">
                <ACheckbox v-model:checked="settings.ldapEnable">Enabled</ACheckbox>
                <ACheckbox v-model:checked="settings.ldapUseTLS">TLS</ACheckbox>
                <ACheckbox v-model:checked="settings.ldapInvertFlag">Invert Flag</ACheckbox>
                <ACheckbox v-model:checked="settings.ldapAutoCreate">Auto Create</ACheckbox>
                <ACheckbox v-model:checked="settings.ldapAutoDelete">Auto Delete</ACheckbox>
              </div>
            </FormSection>

            <FormSection eyebrow="LDAP" title="Connection">
              <div class="form-grid">
                <AFormItem label="Host">
                  <AInput v-model:value="settings.ldapHost" />
                </AFormItem>
                <AFormItem label="Port">
                  <AInputNumber
                    v-model:value="settings.ldapPort"
                    class="full-width"
                    :min="1"
                    :max="65535"
                  />
                </AFormItem>
                <AFormItem label="Bind DN">
                  <AInput v-model:value="settings.ldapBindDN" />
                </AFormItem>
                <AFormItem label="Password">
                  <AInput v-model:value="settings.ldapPassword" type="password" />
                </AFormItem>
                <AFormItem label="Base DN">
                  <AInput v-model:value="settings.ldapBaseDN" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="LDAP" title="User Mapping">
              <div class="form-grid">
                <AFormItem label="User Filter">
                  <AInput v-model:value="settings.ldapUserFilter" />
                </AFormItem>
                <AFormItem label="User Attr">
                  <AInput v-model:value="settings.ldapUserAttr" />
                </AFormItem>
                <AFormItem label="VLESS Field">
                  <AInput v-model:value="settings.ldapVlessField" />
                </AFormItem>
                <AFormItem label="Flag Field">
                  <AInput v-model:value="settings.ldapFlagField" />
                </AFormItem>
                <AFormItem label="Truthy Values">
                  <AInput v-model:value="settings.ldapTruthyValues" />
                </AFormItem>
              </div>
            </FormSection>

            <FormSection eyebrow="LDAP" title="Sync Defaults">
              <div class="form-grid">
                <AFormItem label="Sync Cron">
                  <AInput v-model:value="settings.ldapSyncCron" />
                </AFormItem>
                <AFormItem label="Inbound Tags">
                  <AInput v-model:value="settings.ldapInboundTags" />
                </AFormItem>
                <AFormItem label="Default Total GB">
                  <AInputNumber
                    v-model:value="settings.ldapDefaultTotalGB"
                    class="full-width"
                    :min="0"
                  />
                </AFormItem>
                <AFormItem label="Default Expiry Days">
                  <AInputNumber
                    v-model:value="settings.ldapDefaultExpiryDays"
                    class="full-width"
                    :min="0"
                  />
                </AFormItem>
                <AFormItem label="Default Limit IP">
                  <AInputNumber
                    v-model:value="settings.ldapDefaultLimitIP"
                    class="full-width"
                    :min="0"
                  />
                </AFormItem>
              </div>
            </FormSection>
          </AForm>
        </ATabPane>

        <ATabPane key="backup" tab="Backup">
          <FormSection
            eyebrow="Backup"
            title="Database Backup / Restore"
            description="Database import uses the existing legacy restore path and restarts Xray after import."
          >
            <template #actions>
              <AButton :loading="downloadingDb" @click="downloadDb">
                <template #icon><DownloadOutlined /></template>
                Download
              </AButton>
              <AButton :loading="importingDb" danger @click="openDbFilePicker">
                <template #icon><ImportOutlined /></template>
                Import
              </AButton>
            </template>
            <AAlert
              type="warning"
              message="Database import uses the existing legacy restore path and restarts Xray after import."
            />
            <!-- eslint-disable vue/html-self-closing -->
            <input
              ref="dbFileInput"
              aria-label="Import database file"
              accept=".db,.sqlite,.sqlite3"
              class="visually-hidden"
              type="file"
              @change="handleDbFileChange"
            />
            <!-- eslint-enable vue/html-self-closing -->
          </FormSection>

          <FormSection eyebrow="Backup" title="Panel Runtime">
            <template #actions>
              <AButton :loading="restartingPanel" danger @click="confirmRestartPanel">
                Restart
              </AButton>
            </template>
          </FormSection>
        </ATabPane>
      </ATabs>
    </ACard>
  </section>
</template>

<script setup lang="ts">
import {
  CopyOutlined,
  DownloadOutlined,
  ImportOutlined,
  KeyOutlined,
  ReloadOutlined,
  SaveOutlined,
  UndoOutlined,
} from '@ant-design/icons-vue';
import {
  Alert as AAlert,
  Button as AButton,
  Card as ACard,
  Checkbox as ACheckbox,
  Form as AForm,
  FormItem as AFormItem,
  Input as AInput,
  InputNumber as AInputNumber,
  Modal,
  Select as ASelect,
  Space as ASpace,
  Switch as ASwitch,
  TabPane as ATabPane,
  Tabs as ATabs,
  message,
} from 'ant-design-vue';
import { computed, onMounted, ref } from 'vue';

import { downloadDatabase, importDatabase } from '@/api/server';
import {
  getAllSettings,
  getDefaultSettings,
  restartPanel,
  updateSettings,
  updateUserCredentials,
} from '@/api/settings';
import PageHeader from '@/components/PageHeader.vue';
import FormSection from '@/components/FormSection.vue';
import type { PanelSettings, UserCredentialsUpdateForm } from '@/types/settings';
import { hasInjectedRuntimeConfig } from '@/types/runtime';
import { copyText, downloadBlob } from '@/utils/textExport';

type SettingsTab =
  | 'panel'
  | 'security'
  | 'subscription'
  | 'formats'
  | 'telegram'
  | 'ldap'
  | 'backup';

type PanelProxyScheme = 'http' | 'https' | 'socks5' | 'socks5h';

const activeTab = ref<SettingsTab>('panel');
const settings = ref<PanelSettings>(createEmptySettings());
const loadedSettings = ref<PanelSettings | null>(null);
const twoFactorCode = ref('');
const panelProxyScheme = ref<PanelProxyScheme>('socks5');
const credentials = ref<UserCredentialsUpdateForm>({
  oldUsername: '',
  oldPassword: '',
  newUsername: '',
  newPassword: '',
});
const dbFileInput = ref<HTMLInputElement | null>(null);
const loading = ref(false);
const saving = ref(false);
const downloadingDb = ref(false);
const importingDb = ref(false);
const restartingPanel = ref(false);
const updatingCredentials = ref(false);
const loadingDefaults = ref(false);
const error = ref('');

interface RecommendedSubscriptionProfile {
  client: string;
  platform: string;
  target: string;
  format: string;
}

interface RecommendedSubscriptionLink extends RecommendedSubscriptionProfile {
  url: string;
}

const recommendedSubscriptionProfiles: readonly RecommendedSubscriptionProfile[] = [
  {
    client: 'Generic URI',
    platform: 'Windows / macOS / Android',
    target: 'generic',
    format: 'URI',
  },
  {
    client: 'v2rayN',
    platform: 'Windows',
    target: 'v2rayn',
    format: 'URI',
  },
  {
    client: 'Shadowrocket',
    platform: 'iOS',
    target: 'shadowrocket',
    format: 'URI',
  },
  {
    client: 'Stash',
    platform: 'iOS / macOS',
    target: 'stash',
    format: 'Clash/Mihomo',
  },
  {
    client: 'Mihomo',
    platform: 'Windows / macOS / Linux / OpenWrt',
    target: 'mihomo',
    format: 'Clash/Mihomo',
  },
  {
    client: 'xray-core',
    platform: 'Linux / Headless',
    target: 'xray',
    format: 'Xray JSON',
  },
  {
    client: 'WireGuard',
    platform: 'Official WireGuard clients',
    target: 'wireguard',
    format: 'WireGuard Config',
  },
];

const clashAiPolicyModeOptions = [
  { label: 'Claude Only (Legacy Default)', value: 'claude-only' },
  { label: 'Split Groups (Claude / OpenAI / Gemini / Antigravity)', value: 'split' },
  { label: 'Unified Group (AI-STRICT)', value: 'unified' },
];

const clashAiGroupTypeOptions = [
  { label: 'Manual Select (select - Sticky Exit)', value: 'select' },
  { label: 'Priority Failover (fallback)', value: 'fallback' },
];

const settingsLoaded = computed(() => Boolean(loadedSettings.value));
const requiresTwoFactorCode = computed(() =>
  loadedSettings.value?.twoFactorEnable
    ? !settings.value.twoFactorEnable || settings.value.twoFactorToken.trim() !== ''
    : settings.value.twoFactorEnable,
);
const settingsChanged = computed(
  () =>
    Boolean(loadedSettings.value) &&
    JSON.stringify(settings.value) !== JSON.stringify(loadedSettings.value),
);
const jsonWarnings = computed(() =>
  [
    jsonFieldWarning('JSON Fragment', settings.value.subJsonFragment),
    jsonFieldWarning('JSON Noises', settings.value.subJsonNoises),
    jsonFieldWarning('JSON Mux', settings.value.subJsonMux),
    jsonFieldWarning('JSON Rules', settings.value.subJsonRules),
  ].filter(Boolean),
);
const twoFactorSetupUri = computed(() => {
  const secret = settings.value.twoFactorToken.trim();
  if (!secret) {
    return 'Generate a token to create a two-factor setup URI.';
  }
  const issuer = 'SuperXray';
  const account = 'panel';
  return `otpauth://totp/${encodeURIComponent(`${issuer}:${account}`)}?secret=${encodeURIComponent(secret)}&issuer=${encodeURIComponent(issuer)}`;
});
const subscriptionPublicLinks = computed(() =>
  [
    { label: 'URI', value: settings.value.subURI.trim() },
    { label: 'JSON', value: settings.value.subJsonURI.trim() },
    { label: 'Clash', value: settings.value.subClashURI.trim() },
  ].filter((link) => link.value.length > 0),
);
const subscriptionPublicLinkText = computed(() => {
  if (subscriptionPublicLinks.value.length === 0) {
    return 'No subscription public links configured. Use Fill Defaults or enter URI values first.';
  }
  return subscriptionPublicLinks.value.map((link) => `${link.label}: ${link.value}`).join('\n');
});
const recommendedSubscriptionLinks = computed<RecommendedSubscriptionLink[]>(() => {
  const baseUrl = settings.value.subURI.trim();
  if (!baseUrl) {
    return [];
  }
  return recommendedSubscriptionProfiles.map((profile) => ({
    ...profile,
    url: withSubscriptionTarget(baseUrl, profile.target),
  }));
});
const recommendedSubscriptionLinkText = computed(() =>
  recommendedSubscriptionLinks.value
    .map((link) => `${link.client} (${link.platform}, ${link.format}): ${link.url}`)
    .join('\n'),
);

const datepickerOptions = [
  { label: 'Gregorian', value: 'gregorian' },
  { label: 'Jalali', value: 'jalali' },
];
const panelProxySchemeOptions: Array<{ label: string; value: PanelProxyScheme }> = [
  { label: 'HTTP', value: 'http' },
  { label: 'HTTPS', value: 'https' },
  { label: 'SOCKS5', value: 'socks5' },
  { label: 'SOCKS5H (Remote DNS)', value: 'socks5h' },
];
const panelProxyAddress = computed({
  get: () =>
    parsePanelProxy(settings.value.panelProxy)?.address ?? settings.value.panelProxy.trim(),
  set: (address: string) => {
    const parsed = parsePanelProxy(address);
    const scheme = parsed ? parsed.scheme : panelProxyScheme.value;
    const host = (parsed ? parsed.address : address).trim();
    if (parsed) {
      panelProxyScheme.value = parsed.scheme;
    }
    settings.value.panelProxy = host ? `${scheme}://${host}` : '';
  },
});

async function loadSettings() {
  if (!hasInjectedRuntimeConfig()) {
    return;
  }

  loading.value = true;
  error.value = '';
  try {
    const payload = await getAllSettings({ notifyOnError: false });
    settings.value = cloneSettings(payload);
    loadedSettings.value = cloneSettings(payload);
    twoFactorCode.value = '';
    syncPanelProxyScheme(payload.panelProxy);
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to load settings';
  } finally {
    loading.value = false;
  }
}

function resetForm() {
  if (!loadedSettings.value) {
    return;
  }
  settings.value = cloneSettings(loadedSettings.value);
  twoFactorCode.value = '';
  syncPanelProxyScheme(settings.value.panelProxy);
  error.value = '';
}

function updatePanelProxyScheme(scheme: PanelProxyScheme) {
  const current = settings.value.panelProxy;
  const address = parsePanelProxy(current)?.address ?? current.trim();
  panelProxyScheme.value = scheme;
  settings.value.panelProxy = address ? `${scheme}://${address}` : '';
}

function syncPanelProxyScheme(value: string) {
  const parsed = parsePanelProxy(value);
  if (parsed) {
    panelProxyScheme.value = parsed.scheme;
  }
}

function parsePanelProxy(value: string): { scheme: PanelProxyScheme; address: string } | null {
  const match = /^(http|https|socks5|socks5h):\/\/(.*)$/i.exec(value.trim());
  if (!match) {
    return null;
  }
  const nested = /^(http|https|socks5|socks5h):\/\/(.*)$/i.exec(match[2].trim());
  return {
    scheme: (nested ? nested[1] : match[1]).toLowerCase() as PanelProxyScheme,
    address: (nested ? nested[2] : match[2]).trim(),
  };
}

function confirmSave() {
  Modal.confirm({
    title: 'Save panel settings?',
    content:
      'Settings are saved through the existing settings endpoint and legacy-compatible data model.',
    okText: 'Save',
    onOk: saveSettings,
  });
}

async function saveSettings() {
  if (requiresTwoFactorCode.value && !/^\d{6}$/.test(twoFactorCode.value.trim())) {
    activeTab.value = 'security';
    error.value = 'Enter the six-digit authenticator code before saving this security change.';
    return;
  }
  saving.value = true;
  error.value = '';
  try {
    await updateSettings(
      { ...settings.value, twoFactorCode: twoFactorCode.value.trim() },
      { notifyOnError: false },
    );
    settings.value.twoFactorToken = '';
    twoFactorCode.value = '';
    loadedSettings.value = cloneSettings(settings.value);
    void message.success('Settings saved');
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to save settings';
  } finally {
    saving.value = false;
  }
}

function confirmUpdateCredentials() {
  if (
    !credentials.value.oldUsername ||
    !credentials.value.oldPassword ||
    !credentials.value.newUsername ||
    !credentials.value.newPassword
  ) {
    error.value = 'All credential fields are required';
    return;
  }

  Modal.confirm({
    title: 'Update login credentials?',
    content: 'You may need to sign in again after this change.',
    okButtonProps: { danger: true },
    okText: 'Update',
    onOk: updateCredentials,
  });
}

function generateTwoFactorToken() {
  settings.value.twoFactorEnable = true;
  settings.value.twoFactorToken = randomBase32Secret();
  void message.success('Two-factor token generated; save settings to apply it');
}

function disableTwoFactor() {
  settings.value.twoFactorEnable = false;
  settings.value.twoFactorToken = '';
  void message.success('Two-factor settings cleared; save settings to apply it');
}

async function copySubscriptionLinks() {
  if (subscriptionPublicLinks.value.length === 0) {
    void message.warning('No subscription public links to copy');
    return;
  }
  await copyText(subscriptionPublicLinkText.value);
  void message.success('Subscription links copied');
}

/** 复制单条推荐客户端订阅链接。 */
async function copyRecommendedLink(value: string) {
  const link = value.trim();
  if (!link) {
    void message.warning('Subscription link is empty');
    return;
  }
  await copyText(link);
  void message.success('Recommended link copied');
}

/** 批量复制全部推荐客户端订阅链接。 */
async function copyRecommendedLinks() {
  if (recommendedSubscriptionLinks.value.length === 0) {
    void message.warning('No recommended subscription links to copy');
    return;
  }
  await copyText(recommendedSubscriptionLinkText.value);
  void message.success('Recommended subscription links copied');
}

/** 在新窗口打开经过协议白名单校验的公开订阅链接。 */
function openPublicLink(value: string) {
  const link = value.trim();
  if (!link) {
    void message.warning('Subscription link is empty');
    return;
  }
  if (!isSafePublicLink(link)) {
    void message.warning('Only http and https subscription links can be opened');
    return;
  }
  window.open(link, '_blank', 'noopener,noreferrer');
}

async function updateCredentials() {
  updatingCredentials.value = true;
  error.value = '';
  try {
    await updateUserCredentials(credentials.value, { notifyOnError: false });
    credentials.value = {
      oldUsername: '',
      oldPassword: '',
      newUsername: '',
      newPassword: '',
    };
    void message.success('Credentials updated');
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to update credentials';
  } finally {
    updatingCredentials.value = false;
  }
}

async function downloadDb() {
  downloadingDb.value = true;
  error.value = '';
  try {
    const blob = await downloadDatabase({ notifyOnError: false });
    downloadBlob(`superxray-${new Date().toISOString().slice(0, 10)}.db`, blob);
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to download database';
  } finally {
    downloadingDb.value = false;
  }
}

function openDbFilePicker() {
  dbFileInput.value?.click();
}

function handleDbFileChange(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) {
    return;
  }

  Modal.confirm({
    title: `Import ${file.name}?`,
    content: 'The legacy import path validates the SQLite database and restarts Xray after import.',
    okButtonProps: { danger: true },
    okText: 'Import',
    onOk: () => runImportDb(file),
  });
}

async function runImportDb(file: File) {
  importingDb.value = true;
  error.value = '';
  try {
    await importDatabase(file, { notifyOnError: false });
    void message.success('Database imported');
    await loadSettings();
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to import database';
  } finally {
    importingDb.value = false;
  }
}

function confirmRestartPanel() {
  Modal.confirm({
    title: 'Restart panel?',
    content: 'The panel process will restart through the existing legacy path.',
    okButtonProps: { danger: true },
    okText: 'Restart',
    onOk: runRestartPanel,
  });
}

async function runRestartPanel() {
  restartingPanel.value = true;
  error.value = '';
  try {
    await restartPanel({ notifyOnError: false });
    void message.success('Panel restart command sent');
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : 'Failed to restart panel';
  } finally {
    restartingPanel.value = false;
  }
}

async function applySubscriptionDefaults() {
  if (!hasInjectedRuntimeConfig()) {
    return;
  }

  loadingDefaults.value = true;
  error.value = '';
  try {
    const defaults = await getDefaultSettings({ notifyOnError: false });
    settings.value.subTitle = defaults.subTitle || settings.value.subTitle;
    settings.value.subURI = defaults.subURI || settings.value.subURI;
    settings.value.subJsonURI = defaults.subJsonURI || settings.value.subJsonURI;
    settings.value.subClashURI = defaults.subClashURI || settings.value.subClashURI;
    void message.success('Default subscription URIs applied');
  } catch (caught) {
    error.value =
      caught instanceof Error ? caught.message : 'Failed to generate subscription defaults';
  } finally {
    loadingDefaults.value = false;
  }
}

function cloneSettings(value: PanelSettings): PanelSettings {
  return JSON.parse(JSON.stringify(value)) as PanelSettings;
}

function jsonFieldWarning(label: string, value: string): string {
  if (!value.trim()) {
    return '';
  }
  try {
    JSON.parse(value);
    return '';
  } catch {
    return `${label} is not valid JSON`;
  }
}

/** 为基础订阅地址追加或替换目标客户端参数。 */
function withSubscriptionTarget(baseUrl: string, target: string): string {
  const trimmed = baseUrl.trim();
  if (!trimmed) {
    return '';
  }
  try {
    const url = new URL(trimmed);
    url.searchParams.set('target', target);
    return url.toString();
  } catch {
    const separator = trimmed.includes('?') ? '&' : '?';
    return `${trimmed}${separator}target=${encodeURIComponent(target)}`;
  }
}

/** 判断公开订阅链接是否允许被前端直接打开。 */
function isSafePublicLink(value: string): boolean {
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:';
  } catch {
    return false;
  }
}

function randomBase32Secret(length = 32): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const bytes = new Uint8Array(length);
  window.crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => alphabet[byte % alphabet.length]).join('');
}

function createEmptySettings(): PanelSettings {
  return {
    webListen: '',
    webDomain: '',
    webPort: 2053,
    webCertFile: '',
    webKeyFile: '',
    webBasePath: '/',
    sessionMaxAge: 360,
    panelProxy: '',
    pageSize: 25,
    expireDiff: 0,
    trafficDiff: 0,
    remarkModel: '-ieo',
    datepicker: 'gregorian',
    tgBotEnable: false,
    tgBotToken: '',
    tgBotProxy: '',
    tgBotAPIServer: '',
    tgBotChatId: '',
    tgRunTime: '@daily',
    tgBotBackup: false,
    tgBotLoginNotify: true,
    tgCpu: 80,
    tgLang: 'en-US',
    timeLocation: 'Local',
    twoFactorEnable: false,
    twoFactorToken: '',
    subEnable: true,
    subJsonEnable: false,
    subTitle: '',
    subSupportUrl: '',
    subProfileUrl: '',
    subAnnounce: '',
    subEnableRouting: true,
    subRoutingRules: '',
    subListen: '',
    subPort: 2096,
    subPath: '/sub/',
    subDomain: '',
    subCertFile: '',
    subKeyFile: '',
    subUpdates: 12,
    externalTrafficInformEnable: false,
    externalTrafficInformURI: '',
    subEncrypt: true,
    subShowInfo: true,
    subURI: '',
    subJsonPath: '/json/',
    subJsonURI: '',
    subClashEnable: true,
    subClashFullTemplateEnable: false,
    subClashAiPolicyMode: 'claude-only',
    subClashAiGroupType: 'select',
    subClashAiResidentialOnly: false,
    subClashAiBlockQuic: false,
    subClashDnsFollowAiGroup: true,
    subClashAiExtraRules: '',
    subClashRuleProviderBase: '',
    subClashPath: '/clash/',
    subClashURI: '',
    subJsonFragment: '',
    subJsonNoises: '',
    subJsonMux: '',
    subJsonRules: '',
    ldapEnable: false,
    ldapHost: '',
    ldapPort: 389,
    ldapUseTLS: false,
    ldapBindDN: '',
    ldapPassword: '',
    ldapBaseDN: '',
    ldapUserFilter: '(objectClass=person)',
    ldapUserAttr: 'mail',
    ldapVlessField: 'vless_enabled',
    ldapSyncCron: '@every 1m',
    ldapFlagField: '',
    ldapTruthyValues: 'true,1,yes,on',
    ldapInvertFlag: false,
    ldapInboundTags: '',
    ldapAutoCreate: false,
    ldapAutoDelete: false,
    ldapDefaultTotalGB: 0,
    ldapDefaultExpiryDays: 0,
    ldapDefaultLimitIP: 0,
  };
}

onMounted(() => {
  void loadSettings();
});
</script>
