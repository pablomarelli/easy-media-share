export type CurrentUser = {
  id: number;
  username: string;
  email: string;
  displayName: string;
  createdAt: string;
  lastSeenAt: string;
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
