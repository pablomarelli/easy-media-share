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
