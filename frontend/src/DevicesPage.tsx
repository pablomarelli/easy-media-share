import { useEffect, useState } from "react";
import {
  createApiToken,
  deleteApiToken,
  listApiTokens,
  type ApiToken,
  type CreatedApiToken,
} from "./api";

type OSKey = "macos" | "linux" | "windows";

export function DevicesPage() {
  const [tokens, setTokens] = useState<ApiToken[] | null>(null);
  const [loadError, setLoadError] = useState(false);
  const [name, setName] = useState("");
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [justCreated, setJustCreated] = useState<CreatedApiToken | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [osTab, setOsTab] = useState<OSKey>("macos");

  useEffect(() => {
    const controller = new AbortController();
    listApiTokens(controller.signal)
      .then((items) => {
        setTokens(items);
        setLoadError(false);
      })
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError")) {
          setLoadError(true);
        }
      });
    return () => controller.abort();
  }, []);

  const handleCreate = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setCreateError("Enter a device or token name.");
      return;
    }
    setCreating(true);
    setCreateError("");
    try {
      const created = await createApiToken(trimmed);
      setJustCreated(created);
      setTokens((current) => [created, ...(current ?? [])]);
      setName("");
    } catch {
      setCreateError("Could not generate token. Try again.");
    } finally {
      setCreating(false);
    }
  };

  const handleRevoke = async (token: ApiToken) => {
    if (
      !window.confirm(
        `Revoke "${token.name}"? Any native CLI using this token will lose access immediately.`,
      )
    ) {
      return;
    }
    setRevokingId(token.id);
    try {
      await deleteApiToken(token.id);
      setTokens((current) =>
        (current ?? []).filter((item) => item.id !== token.id),
      );
      if (justCreated?.id === token.id) {
        setJustCreated(null);
      }
    } finally {
      setRevokingId(null);
    }
  };

  const copyText = async (key: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedKey(key);
      window.setTimeout(() => {
        setCopiedKey((current) => (current === key ? null : current));
      }, 2000);
    } catch {
      // Fallback: user can select text manually
    }
  };

  const origin = window.location.origin;
  const loginCommand = justCreated
    ? `ems login --server ${origin} --token ${justCreated.token}`
    : `ems login --server ${origin} --token <your-token>`;

  const osInstructions: Record<
    OSKey,
    { label: string; install: string; where: string; uninstall: string }
  > = {
    macos: {
      label: "macOS",
      install: `${loginCommand}\nems install-integration`,
      where:
        "Adds Finder Quick Actions → Share with Easy Media Share (~/Library/Services/).",
      uninstall: "ems uninstall-integration && ems logout",
    },
    linux: {
      label: "Linux",
      install: `${loginCommand}\nems install-integration`,
      where:
        "Adds Nautilus script, KDE Dolphin service menu, and XDG Open With (~/.local/share/).",
      uninstall: "ems uninstall-integration && ems logout",
    },
    windows: {
      label: "Windows",
      install: `${loginCommand}\nems.exe install-integration`,
      where:
        "Adds Explorer right-click entry (HKCU) and Send to → Easy Media Share without admin rights.",
      uninstall: "ems.exe uninstall-integration && ems.exe logout",
    },
  };

  return (
    <section className="devices-page">
      <div className="devices-header">
        <div>
          <h1>Native CLI &amp; API Tokens</h1>
          <p className="muted-copy">
            Share files directly from Finder, Windows Explorer, Linux file
            managers, or your terminal via the <code>ems</code> CLI.
          </p>
        </div>
      </div>

      <div className="devices-grid">
        <div className="panel-card">
          <h2>Personal Access Tokens</h2>
          <p className="muted-copy">
            Generate one token per computer. Revoking a token disconnects that
            device immediately.
          </p>

          <form className="token-form" onSubmit={handleCreate}>
            <input
              className="field-input"
              aria-label="Device name"
              placeholder="e.g. MacBook Pro, Linux Desktop"
              maxLength={80}
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
            <button
              className="btn-primary"
              type="submit"
              disabled={creating || !name.trim()}
            >
              {creating ? "Generating..." : "Generate token"}
            </button>
          </form>
          {createError && (
            <p className="inline-alert" role="alert">
              {createError}
            </p>
          )}

          {justCreated && (
            <div className="token-reveal" role="status">
              <div className="token-reveal-head">
                <strong>Token created for {justCreated.name}</strong>
                <span>Shown only once — copy it now.</span>
              </div>
              <div className="copy-field">
                <input
                  aria-label="New API token"
                  readOnly
                  value={justCreated.token}
                />
                <button
                  type="button"
                  className="btn-secondary"
                  onClick={() => copyText("secret", justCreated.token)}
                >
                  {copiedKey === "secret" ? "Copied" : "Copy token"}
                </button>
              </div>
              <div className="token-cmd-box">
                <code>{loginCommand}</code>
                <button
                  type="button"
                  className="btn-ghost"
                  onClick={() => copyText("login", loginCommand)}
                >
                  {copiedKey === "login" ? "Copied" : "Copy command"}
                </button>
              </div>
            </div>
          )}

          <div className="token-list-wrap">
            <h3>Active tokens</h3>
            {loadError ? (
              <p className="inline-alert" role="alert">
                Could not load tokens.
              </p>
            ) : tokens === null ? (
              <p className="muted-copy">Loading tokens...</p>
            ) : tokens.length === 0 ? (
              <p className="muted-copy">No API tokens created yet.</p>
            ) : (
              <ul className="token-list">
                {tokens.map((token) => (
                  <li key={token.id}>
                    <div className="token-meta">
                      <strong>{token.name}</strong>
                      <small>
                        <code>{token.prefix}…</code> · Created{" "}
                        {new Date(token.createdAt).toLocaleDateString()}
                        {token.lastUsedAt
                          ? ` · Last used ${new Date(token.lastUsedAt).toLocaleDateString()}`
                          : " · Never used"}
                      </small>
                    </div>
                    <button
                      type="button"
                      className="btn-danger-outline"
                      disabled={revokingId === token.id}
                      onClick={() => handleRevoke(token)}
                    >
                      {revokingId === token.id ? "Revoking..." : "Revoke"}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>

        <div className="panel-card">
          <h2>Quick Setup &amp; Clean Removal</h2>
          <p className="muted-copy">
            The native client is a standalone Go binary (<code>cli/</code>) with
            zero system-wide modifications.
          </p>

          <div
            className="os-pills"
            role="tablist"
            aria-label="Operating system"
          >
            {(["macos", "linux", "windows"] as const).map((key) => (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={osTab === key}
                className={osTab === key ? "is-active" : ""}
                onClick={() => setOsTab(key)}
              >
                {osInstructions[key].label}
              </button>
            ))}
          </div>

          <div className="setup-block">
            <div className="setup-label">
              1. Sign in &amp; enable right-click
            </div>
            <pre className="code-snippet">{osInstructions[osTab].install}</pre>
            <p className="muted-copy">{osInstructions[osTab].where}</p>
          </div>

          <div className="setup-block">
            <div className="setup-label">
              2. Share from terminal or file menu
            </div>
            <pre className="code-snippet">
              ems share photo.jpg video.mp4{"\n"}ems share --title
              &quot;Trip&quot; --expires 24h ./folder
            </pre>
          </div>

          <div className="setup-block">
            <div className="setup-label">3. Remove cleanly anytime</div>
            <pre className="code-snippet">
              {osInstructions[osTab].uninstall}
            </pre>
          </div>
        </div>
      </div>
    </section>
  );
}
