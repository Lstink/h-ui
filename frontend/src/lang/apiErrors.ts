const messages = {
  unexpected: ["system error", "Internal error"],
  unauthorized: ["unauthorized"],
  permissionDenied: [
    "permission denied",
    "Forbidden: Scanning tools are not allowed",
  ],
  invalidRequest: ["invalid"],
  authenticationFailed: ["authentication failed"],
  sessionExpired: ["token expired"],
  wrongPassword: ["wrong password"],
  missingConfig: ["config not exist"],
  accountNotFound: ["account not exist"],
  accountDisabled: ["this account has been disabled"],
  adminProtected: [
    "admin cannot be deleted",
    "the admin account cannot be deleted",
  ],
  duplicateConnectionPassword: ["connection password already in use"],
  missingConnectionPassword: ["connection password is empty"],
  adminConnectionPassword: [
    "set a connection password different from the administrator login password before sharing",
  ],
  invalidSubscriptionToken: ["invalid subscription token"],
  invalidSubscriptionUrl: ["url decode err"],
  invalidSourceUrl: ["enter a public HTTPS h-ui subscription link"],
  privateSource: ["subscription server must resolve to public addresses"],
  sourceDenied: ["remote subscription is no longer available"],
  sourceFetchFailed: ["could not download the remote subscription"],
  invalidSourceNodes: [
    "remote subscription must contain supported Hysteria 2 nodes",
  ],
  selfSubscription: ["cannot add this panel's subscription as a source"],
  sourceNameTooLong: ["subscription source name must be at most 64 characters"],
  sourceNotFound: ["subscription source not found"],
  sourceConflict: ["subscription source changed, reload and retry"],
  duplicateSource: ["subscription link already added to this account"],
  sourceLimit: ["too many subscription sources for this account"],
  fileTooLarge: ["the file is too big"],
  unsupportedFile: ["file format not supported"],
  fileReadFailed: ["json file read err", "yaml file read err"],
  invalidFileContent: ["content Unmarshal err"],
  fileNotFound: ["file not exist"],
  deleteFileFailed: ["delete file failed", "failed to delete file"],
  uploadFailed: ["file upload failed"],
  certificateNotFound: ["cert not found"],
  hysteriaNotRunning: ["hysteria2 is not running"],
  stopHysteriaFirst: ["please stop hysteria2 first"],
  missingHysteriaConfig: ["hysteria2 config is empty"],
  invalidListenAddress: ["invalid hysteria2 listen address"],
  hysteriaStartFailed: ["start hysteria2 err"],
  hysteriaStopFailed: ["stop hysteria2 err"],
  hysteriaConfigWriteFailed: [
    "marshal hysteria2 config err",
    "create hysteria2 server config file err",
    "hysteria2 config.json file write err",
  ],
  hysteriaDownloadFailed: ["download hysteria2 bin err", "no releases found"],
  hysteriaVersionsFailed: ["get hysteria2 releases failed"],
  hysteriaBinaryRemovalFailed: ["filed remove hysteria2 bin file"],
  trafficApiPort: [
    "get hysteria2 apiPort err",
    "hysteria2 Traffic Stats API (HTTP) Listen is nil",
  ],
  trafficApiFailed: ["http connection error"],
  deviceLimit: ["device limited"],
  missingHost: ["Host is empty"],
  rateLimited: ["click too fast"],
  portHoppingUnsupported: ["port hopping not supported on this system"],
  networkInterfaceMissing: ["no network interface detected"],
  invalidPortRange: ["invalid port value", "the port range is between 0-65535"],
  logReadFailed: ["Unable to read log file"],
  logDecodeFailed: ["Unable to unmarshal log data"],
  logNotFound: ["log file not exist"],
  cpuQueryFailed: ["cpu query failed"],
  memoryQueryFailed: ["mem query failed"],
  diskQueryFailed: ["disk query failed"],
  telegramDisabled: ["telegram not enable"],
  telegramTokenMissing: ["telegram token not set"],
  telegramChatMissing: ["telegram chatId is nil"],
  restartFailed: ["failed to shutdown server"],
} as const;

const errorKeys = new Map<string, string>();
for (const [key, aliases] of Object.entries(messages)) {
  for (const alias of aliases) errorKeys.set(alias, key);
}

const formattedMessages = [
  { pattern: /^username (.+) already exists$/, key: "duplicateUsername" },
  { pattern: /^port: (.*?) is invalid$/, key: "invalidPort" },
  { pattern: /^port (\d+) is taken$|^port: (\d+) is used$/, key: "portInUse" },
  { pattern: /^crt path: (.+) is not exist$/, key: "invalidCertificatePath" },
  { pattern: /^key path: (.+) is not exist$/, key: "invalidKeyPath" },
  { pattern: /^port hopping: (.+) is invalid$/, key: "invalidPortHopping" },
  { pattern: /^invalid port range format: (.+)$/, key: "invalidPortHopping" },
  { pattern: /^apiPort: (.+) is invalid$/, key: "invalidTrafficApiPort" },
  {
    pattern: /^failed to download file, status code: (\d+)$/,
    key: "downloadStatus",
  },
  { pattern: /^yaml: line (\d+):/, key: "invalidYamlLine" },
];

export function resolveApiError(message: unknown):
  | {
      key: string;
      params?: { value: string };
    }
  | undefined {
  if (typeof message !== "string") return undefined;
  const text = message.trim();
  const key = errorKeys.get(text);
  if (key) return { key: `apiErrors.${key}` };
  for (const { pattern, key } of formattedMessages) {
    const match = pattern.exec(text);
    if (match) {
      return {
        key: `apiErrors.${key}`,
        params: { value: match[1] ?? match[2] },
      };
    }
  }
  if (text.startsWith("yaml:")) return { key: "apiErrors.invalidFileContent" };
  return undefined;
}
