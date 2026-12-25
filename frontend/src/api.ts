export type CurrentUser = {
  id: number;
  username: string;
  email: string;
  displayName: string;
  createdAt: string;
  lastSeenAt: string;
};

export type UploadConfig = {
  maxFileSize: number;
  maxDropSize: number;
  maxFilesPerDrop: number;
  chunkSize: number;
};

export type ShareFileInput = {
  name: string;
  contentType: string;
  sizeBytes: number;
};

export type ExpectedFile = ShareFileInput & {
  id: string;
  position: number;
};

export type OwnerShareStatus =
  "pending" | "active" | "revoked" | "expired" | "cleanup_pending";

export type OwnerShare = {
  id: string;
  status: OwnerShareStatus;
  title: string;
  message: string;
  expiresAt: number | null;
  files: ExpectedFile[];
  completedFiles: number;
  publicToken?: string;
  publicPath?: string;
};

export type OwnerShareSummary = {
  id: string;
  status: OwnerShareStatus;
  title: string;
  expiresAt: number | null;
  createdAt: number;
  expectedFiles: number;
  completedFiles: number;
  publicPath?: string;
  thumbnailFileId?: string;
};

export type ShareUpdate = {
  title?: string;
  message?: string;
  expiresAt?: number | null;
};

export type OwnerPublicLink = {
  publicToken: string;
  publicPath: string;
};

export type OwnerAccess =
  | { status: "active"; publicToken: string; publicPath: string }
  | { status: "revoked"; publicToken: ""; publicPath: "" };

export type OwnerCleanup = {
  id: string;
  status: "cleanup_pending";
};

export type PublicShare = {
  title: string;
  message: string;
  expiresAt: number | null;
  files: Array<{
    id: string;
    name: string;
    contentType: string;
    sizeBytes: number;
  }>;
};

export type ApiToken = {
  id: string;
  name: string;
  prefix: string;
  createdAt: string;
  lastUsedAt: string | null;
};

export type CreatedApiToken = ApiToken & {
  token: string;
};

export class APIError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

export async function getCurrentUser(
  signal: AbortSignal,
): Promise<CurrentUser> {
  const response = await fetch("/api/me", {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new Error(`Current user request failed with ${response.status}`);
  }

  return (await response.json()) as CurrentUser;
}

export async function getUploadConfig(
  signal: AbortSignal,
): Promise<UploadConfig> {
  const response = await fetch("/api/uploads/config", {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new Error(
      `Upload configuration request failed with ${response.status}`,
    );
  }

  return (await response.json()) as UploadConfig;
}

export async function createShare(
  files: ShareFileInput[],
): Promise<OwnerShare> {
  const response = await fetch("/api/shares", {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify({ files }),
  });
  if (!response.ok) {
    throw new Error(`Share creation failed with ${response.status}`);
  }
  return (await response.json()) as OwnerShare;
}

export async function getShare(
  id: string,
  signal?: AbortSignal,
): Promise<OwnerShare> {
  const response = await fetch(`/api/shares/${encodeURIComponent(id)}`, {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new APIError(
      `Share request failed with ${response.status}`,
      response.status,
    );
  }
  return (await response.json()) as OwnerShare;
}

export async function updateShare(
  id: string,
  update: ShareUpdate,
): Promise<OwnerShare> {
  const response = await fetch(`/api/shares/${encodeURIComponent(id)}`, {
    method: "PATCH",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify(update),
  });
  if (!response.ok) {
    throw new Error(`Share update failed with ${response.status}`);
  }
  return (await response.json()) as OwnerShare;
}

export async function rotateShareToken(id: string): Promise<OwnerPublicLink> {
  const response = await fetch(
    `/api/shares/${encodeURIComponent(id)}/rotate-token`,
    {
      method: "POST",
      headers: { Accept: "application/json" },
    },
  );
  if (!response.ok) {
    throw new Error(`Share token rotation failed with ${response.status}`);
  }
  return (await response.json()) as OwnerPublicLink;
}

export async function setShareAccess(
  id: string,
  status: OwnerAccess["status"],
): Promise<OwnerAccess> {
  const response = await fetch(`/api/shares/${encodeURIComponent(id)}/access`, {
    method: "PUT",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify({ status }),
  });
  if (!response.ok) {
    throw new Error(`Share access update failed with ${response.status}`);
  }
  return (await response.json()) as OwnerAccess;
}

export async function deleteShare(id: string): Promise<OwnerCleanup> {
  const response = await fetch(`/api/shares/${encodeURIComponent(id)}`, {
    method: "DELETE",
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new Error(`Share deletion failed with ${response.status}`);
  }
  return (await response.json()) as OwnerCleanup;
}

export async function getOwnerShares(
  signal: AbortSignal,
): Promise<OwnerShareSummary[]> {
  const response = await fetch("/api/shares", {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new Error(`Owner shares request failed with ${response.status}`);
  }
  return (await response.json()) as OwnerShareSummary[];
}

export async function getPublicShare(
  token: string,
  signal: AbortSignal,
): Promise<PublicShare> {
  const response = await fetch(
    `/api/public/shares/${encodeURIComponent(token)}`,
    { signal, headers: { Accept: "application/json" } },
  );
  if (!response.ok) {
    throw new Error(`Public share request failed with ${response.status}`);
  }
  return (await response.json()) as PublicShare;
}

export function publicFileURL(token: string, fileID: string): string {
  return `/api/public/shares/${encodeURIComponent(token)}/files/${encodeURIComponent(fileID)}`;
}

export function publicDownloadAllURL(token: string): string {
  return `/api/public/shares/${encodeURIComponent(token)}/download`;
}

export async function listApiTokens(signal?: AbortSignal): Promise<ApiToken[]> {
  const response = await fetch("/api/tokens", {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new APIError(
      `API tokens request failed with ${response.status}`,
      response.status,
    );
  }
  return (await response.json()) as ApiToken[];
}

export async function createApiToken(name: string): Promise<CreatedApiToken> {
  const response = await fetch("/api/tokens", {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify({ name }),
  });
  if (!response.ok) {
    throw new APIError(
      `Create token request failed with ${response.status}`,
      response.status,
    );
  }
  return (await response.json()) as CreatedApiToken;
}

export async function deleteApiToken(id: string): Promise<void> {
  const response = await fetch(`/api/tokens/${encodeURIComponent(id)}`, {
    method: "DELETE",
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new APIError(
      `Revoke token request failed with ${response.status}`,
      response.status,
    );
  }
}
