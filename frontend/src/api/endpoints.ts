const encodePath = (value: string | number) => encodeURIComponent(String(value));

export const legacyEndpoints = {
  auth: {
    login: 'login',
    twoFactorEnabled: 'getTwoFactorEnable',
  },
  cores: {
    instances: 'panel/api/cores/instances',
    status: (id: string) => `panel/api/cores/instances/${encodePath(id)}/status`,
    validate: (id: string) => `panel/api/cores/instances/${encodePath(id)}/validate`,
    start: (id: string) => `panel/api/cores/instances/${encodePath(id)}/start`,
    stop: (id: string) => `panel/api/cores/instances/${encodePath(id)}/stop`,
    restart: (id: string) => `panel/api/cores/instances/${encodePath(id)}/restart`,
  },
  server: {
    status: 'panel/api/server/status',
    xrayVersions: 'panel/api/server/getXrayVersion',
    checkUpdate: 'panel/api/server/checkUpdate',
    restartXray: 'panel/api/server/restartXrayService',
    stopXray: 'panel/api/server/stopXrayService',
    installXray: (version: string) => `panel/api/server/installXray/${encodePath(version)}`,
    updateGeofile: (fileName?: string) =>
      fileName
        ? `panel/api/server/updateGeofile/${encodePath(fileName)}`
        : 'panel/api/server/updateGeofile',
    logs: (count: number) => `panel/api/server/logs/${encodePath(count)}`,
    xrayLogs: (count: number) => `panel/api/server/xraylogs/${encodePath(count)}`,
    database: 'panel/api/server/getDb',
    importDatabase: 'panel/api/server/importDB',
    selfSignedCertificate: 'panel/api/server/getNewSelfSignedCert',
  },
  customGeo: {
    list: 'panel/api/custom-geo/list',
    add: 'panel/api/custom-geo/add',
    update: (id: number) => `panel/api/custom-geo/update/${encodePath(id)}`,
    delete: (id: number) => `panel/api/custom-geo/delete/${encodePath(id)}`,
    download: (id: number) => `panel/api/custom-geo/download/${encodePath(id)}`,
    updateAll: 'panel/api/custom-geo/update-all',
  },
  inbounds: {
    list: 'panel/api/inbounds/list',
    add: 'panel/api/inbounds/add',
    update: (id: number) => `panel/api/inbounds/update/${encodePath(id)}`,
    delete: (id: number) => `panel/api/inbounds/del/${encodePath(id)}`,
    import: 'panel/api/inbounds/import',
    addClient: 'panel/api/inbounds/addClient',
    copyClients: (id: number) => `panel/api/inbounds/${encodePath(id)}/copyClients`,
    updateClient: (clientId: string) => `panel/api/inbounds/updateClient/${encodePath(clientId)}`,
    deleteClient: (id: number, clientId: string) =>
      `panel/api/inbounds/${encodePath(id)}/delClient/${encodePath(clientId)}`,
    resetClientTraffic: (id: number, email: string) =>
      `panel/api/inbounds/${encodePath(id)}/resetClientTraffic/${encodePath(email)}`,
    resetTraffic: (id: number) => `panel/api/inbounds/resetTraffic/${encodePath(id)}`,
    resetAllTraffics: 'panel/api/inbounds/resetAllTraffics',
    resetAllClientTraffics: (id: number) =>
      `panel/api/inbounds/resetAllClientTraffics/${encodePath(id)}`,
    deleteDepletedClients: (id: number) =>
      `panel/api/inbounds/delDepletedClients/${encodePath(id)}`,
    onlines: 'panel/api/inbounds/onlines',
    lastOnline: 'panel/api/inbounds/lastOnline',
    clientIps: (email: string) => `panel/api/inbounds/clientIps/${encodePath(email)}`,
    clearClientIps: (email: string) => `panel/api/inbounds/clearClientIps/${encodePath(email)}`,
  },
  xray: {
    setting: 'panel/api/xray/',
    templateStatus: 'panel/api/xray/templateStatus',
    update: 'panel/api/xray/update',
    result: 'panel/api/xray/getXrayResult',
    outboundsTraffic: 'panel/api/xray/getOutboundsTraffic',
    resetOutboundsTraffic: 'panel/api/xray/resetOutboundsTraffic',
    testOutbound: 'panel/api/xray/testOutbound',
    warp: (action: string) => `panel/api/xray/warp/${encodePath(action)}`,
    nord: (action: string) => `panel/api/xray/nord/${encodePath(action)}`,
  },
  settings: {
    all: 'panel/api/setting/all',
    defaultSettings: 'panel/api/setting/defaultSettings',
    update: 'panel/api/setting/update',
    updateUser: 'panel/api/setting/updateUser',
    restartPanel: 'panel/api/setting/restartPanel',
  },
} as const;
