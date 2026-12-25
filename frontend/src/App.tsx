import { useEffect, useRef, useState } from "react";
import {
  NavLink,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
} from "react-router";
import Uppy from "@uppy/core";
import GoldenRetriever from "@uppy/golden-retriever";
import Tus from "@uppy/tus";
import { DevicesPage } from "./DevicesPage";
import { ShareFiles } from "./ShareFiles";
import { ShareThumbnail } from "./ShareThumbnail";
import { UploadComposer } from "./UploadComposer";
import {
  deleteShare,
  getCurrentUser,
  getOwnerShares,
  getPublicShare,
  getShare,
  getUploadConfig,
  publicDownloadAllURL,
  publicFileURL,
  rotateShareToken,
  setShareAccess,
  APIError,
  type CurrentUser,
  type OwnerShare,
  type OwnerShareSummary,
  type PublicShare,
  type ShareUpdate,
  type UploadConfig,
  updateShare,
} from "./api";
import { destroyShareUppy, type ShareUploadMeta } from "./shareUpload";

type ServerStatus = "checking" | "online" | "offline";
type Theme = "light" | "dark";

function useTheme(): [Theme, () => void] {
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      const saved = localStorage.getItem("ems-theme");
      if (saved === "light" || saved === "dark") return saved;
    } catch {
      // ignore storage errors
    }
    return "light";
  });

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", theme);
    try {
      localStorage.setItem("ems-theme", theme);
    } catch {
      // ignore storage errors
    }
  }, [theme]);

  return [
    theme,
    () => setTheme((current) => (current === "dark" ? "light" : "dark")),
  ];
}

export function App() {
  const location = useLocation();
  const [theme, toggleTheme] = useTheme();
  if (location.pathname.startsWith("/s/")) {
    return <PublicApp theme={theme} onToggleTheme={toggleTheme} />;
  }
  return <OwnerApp theme={theme} onToggleTheme={toggleTheme} />;
}

export async function prepareRecoveryServiceWorker(): Promise<boolean> {
  if (!("serviceWorker" in navigator)) return false;
  const expectedURL = new URL("/sw.js", window.location.href).href;
  const controlsPage = () =>
    navigator.serviceWorker.controller?.scriptURL === expectedURL;

  try {
    if (controlsPage()) return true;
    await navigator.serviceWorker.register("/sw.js", { type: "module" });
    if (controlsPage()) return true;
    const workerActivated = await new Promise<boolean>((resolve) => {
      const timeout = window.setTimeout(() => resolve(false), 3_000);
      void navigator.serviceWorker.ready.then(
        () => {
          window.clearTimeout(timeout);
          resolve(true);
        },
        () => {
          window.clearTimeout(timeout);
          resolve(false);
        },
      );
    });
    if (!workerActivated) return false;
    if (controlsPage()) return true;

    return await new Promise<boolean>((resolve) => {
      const finish = (ready: boolean) => {
        window.clearTimeout(timeout);
        navigator.serviceWorker.removeEventListener(
          "controllerchange",
          onControllerChange,
        );
        resolve(ready);
      };
      const onControllerChange = () => {
        if (controlsPage()) finish(true);
      };
      const timeout = window.setTimeout(() => finish(false), 3_000);
      navigator.serviceWorker.addEventListener(
        "controllerchange",
        onControllerChange,
      );
      if (controlsPage()) finish(true);
    });
  } catch {
    return false;
  }
}

function OwnerApp({
  theme,
  onToggleTheme,
}: {
  theme: Theme;
  onToggleTheme: () => void;
}) {
  const location = useLocation();
  const [serverStatus, setServerStatus] = useState<ServerStatus>("checking");
  const [currentUser, setCurrentUser] = useState<CurrentUser | null>(null);
  const [uploadConfig, setUploadConfig] = useState<UploadConfig | null>(null);
  const [ownerShares, setOwnerShares] = useState<OwnerShareSummary[] | null>(
    null,
  );
  const [ownerSharesError, setOwnerSharesError] = useState(false);
  const [ownerSharesVersion, setOwnerSharesVersion] = useState(0);
  const [ownerSharesLoadedVersion, setOwnerSharesLoadedVersion] = useState(-1);
  const [uppy, setUppy] = useState<Uppy<
    ShareUploadMeta,
    Record<string, never>
  > | null>(null);
  const [recoveryWorkerReady, setRecoveryWorkerReady] = useState<
    boolean | null
  >(import.meta.env.PROD ? null : false);

  useEffect(() => {
    if (!import.meta.env.PROD) return;
    let disposed = false;
    prepareRecoveryServiceWorker().then((ready) => {
      if (!disposed) setRecoveryWorkerReady(ready);
    });
    return () => {
      disposed = true;
    };
  }, []);

  useEffect(() => {
    const controller = new AbortController();

    Promise.all([
      getCurrentUser(controller.signal),
      getUploadConfig(controller.signal),
    ])
      .then(([user, config]) => {
        setCurrentUser(user);
        setUploadConfig(config);
        setServerStatus("online");
      })
      .catch((error: unknown) => {
        if (error instanceof DOMException && error.name === "AbortError") {
          return;
        }
        setServerStatus("offline");
      });

    return () => controller.abort();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const version = ownerSharesVersion;
    setOwnerSharesError(false);
    getOwnerShares(controller.signal)
      .then(setOwnerShares)
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError")) {
          setOwnerSharesError(true);
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setOwnerSharesLoadedVersion(version);
      });
    return () => controller.abort();
  }, [ownerSharesVersion]);

  useEffect(() => {
    if (!ownerShares || ownerSharesLoadedVersion !== ownerSharesVersion) return;
    const now = Date.now();
    const gracePeriod = 24 * 60 * 60 * 1000;
    const cleanupMayBeRunning = ownerShares.some(
      (share) =>
        share.status === "cleanup_pending" ||
        (share.status === "expired" &&
          share.expiresAt !== null &&
          share.expiresAt * 1000 + gracePeriod <= now),
    );
    if (cleanupMayBeRunning) {
      const timer = window.setTimeout(
        () => setOwnerSharesVersion((version) => version + 1),
        5_000,
      );
      return () => window.clearTimeout(timer);
    }
    const nextGraceDeadline = Math.min(
      ...ownerShares
        .filter(
          (share) =>
            (share.status === "active" ||
              share.status === "revoked" ||
              share.status === "expired") &&
            share.expiresAt !== null &&
            share.expiresAt * 1000 + gracePeriod > now,
        )
        .map((share) =>
          share.status === "expired"
            ? share.expiresAt! * 1000 + gracePeriod
            : share.expiresAt! * 1000,
        ),
    );
    if (!Number.isFinite(nextGraceDeadline)) return;
    const delay = nextGraceDeadline - now;
    const timer = window.setTimeout(
      () => setOwnerSharesVersion((version) => version + 1),
      Math.min(delay > 0 ? delay : 5_000, 2_147_483_647),
    );
    return () => window.clearTimeout(timer);
  }, [ownerShares, ownerSharesLoadedVersion, ownerSharesVersion]);

  useEffect(() => {
    if (!uploadConfig || recoveryWorkerReady === null) return;
    const instance = new Uppy<ShareUploadMeta, Record<string, never>>({
      id: "easy-media-share-upload",
      autoProceed: false,
      allowMultipleUploadBatches: false,
      onBeforeFileAdded: (file, files) => {
        const recovering = Object.values(files).some(
          (candidate) => candidate.isRestored,
        );
        return !recovering || files[file.id]?.isGhost === true;
      },
      restrictions: {
        maxFileSize: uploadConfig.maxFileSize,
        maxTotalFileSize: uploadConfig.maxDropSize,
        maxNumberOfFiles: uploadConfig.maxFilesPerDrop,
      },
    })
      .use(Tus, {
        endpoint: "/api/uploads/",
        chunkSize: uploadConfig.chunkSize,
        retryDelays: [0, 1000, 3000, 5000, 10000],
      })
      .use(GoldenRetriever, {
        // Backend validation remains authoritative at 24 hours; keep immutable
        // IndexedDB blobs longer so activity can extend a pending batch.
        expires: 30 * 24 * 60 * 60 * 1000,
        serviceWorker: recoveryWorkerReady,
      });
    setUppy(instance);
    return () => {
      destroyShareUppy(instance);
    };
  }, [uploadConfig, recoveryWorkerReady]);

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="topbar-left">
          <NavLink className="brand" to="/" aria-label="Easy Media Share home">
            <span className="brand-mark" aria-hidden="true">
              EMS
            </span>
            <span>Easy Media Share</span>
          </NavLink>

          <nav className="primary-nav" aria-label="Primary navigation">
            <NavLink to="/" end>
              Dashboard
            </NavLink>
            <NavLink to="/devices">Native &amp; Tokens</NavLink>
            <NavLink to="/about">About</NavLink>
          </nav>
        </div>

        <div className="account-area">
          <button
            type="button"
            className="theme-toggle"
            onClick={onToggleTheme}
            aria-label={
              theme === "dark" ? "Switch to light mode" : "Switch to dark mode"
            }
          >
            {theme === "dark" ? "Light" : "Dark"}
          </button>
          <div
            className={`server-status server-status--${serverStatus}`}
            role="status"
          >
            <span aria-hidden="true" />
            {serverStatus}
          </div>
          {currentUser && <UserBadge user={currentUser} />}
        </div>
      </header>

      <main className="main-container">
        <div hidden={location.pathname !== "/"}>
          <Home
            uploadConfig={uploadConfig}
            uppy={uppy}
            ownerShares={ownerShares}
            ownerSharesError={ownerSharesError}
            onSharePublished={() =>
              setOwnerSharesVersion((version) => version + 1)
            }
          />
        </div>
        <Routes>
          <Route index element={null} />
          <Route path="devices" element={<DevicesPage />} />
          <Route path="about" element={<About />} />
          <Route
            path="shares/:id"
            element={
              <ShareDetail
                onUpdated={() =>
                  setOwnerSharesVersion((version) => version + 1)
                }
              />
            }
          />
          <Route path="*" element={<NotFound />} />
        </Routes>
      </main>
    </div>
  );
}

function UserBadge({ user }: { user: CurrentUser }) {
  const initial = (user.displayName || user.username).charAt(0).toUpperCase();

  return (
    <div className="user-badge" title={user.email}>
      <span aria-hidden="true">{initial}</span>
      <div>
        <strong>{user.displayName}</strong>
        <small>@{user.username}</small>
      </div>
    </div>
  );
}

function Home({
  uploadConfig,
  uppy,
  ownerShares,
  ownerSharesError,
  onSharePublished,
}: {
  uploadConfig: UploadConfig | null;
  uppy: Uppy<ShareUploadMeta, Record<string, never>> | null;
  ownerShares: OwnerShareSummary[] | null;
  ownerSharesError: boolean;
  onSharePublished: () => void;
}) {
  return (
    <section className="split-dashboard">
      <div className="split-left">
        {uploadConfig && uppy ? (
          <UploadComposer
            config={uploadConfig}
            uppy={uppy}
            onSharePublished={onSharePublished}
          />
        ) : (
          <div className="composer-card">
            <div className="upload-loading" role="status">
              Preparing secure uploads...
            </div>
          </div>
        )}
      </div>

      <div className="split-right">
        {ownerSharesError && (
          <p className="owner-shares-error" role="alert">
            Shares are unavailable. Uploads are still ready.
          </p>
        )}
        {ownerShares ? (
          <OwnerShares shares={ownerShares} />
        ) : (
          !ownerSharesError && (
            <div className="library-loading" role="status">
              Loading your shares...
            </div>
          )
        )}
      </div>
    </section>
  );
}

type OwnerShareFilter = "all" | OwnerShareSummary["status"];

function OwnerShares({ shares }: { shares: OwnerShareSummary[] }) {
  const [filter, setFilter] = useState<OwnerShareFilter>("all");
  const [query, setQuery] = useState("");
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [now, setNow] = useState(Date.now);

  useEffect(() => {
    const nextExpiration = Math.min(
      ...shares
        .filter(
          (share) =>
            (share.status === "active" || share.status === "revoked") &&
            share.expiresAt !== null &&
            share.expiresAt * 1000 > now,
        )
        .map((share) => share.expiresAt! * 1000),
    );
    if (!Number.isFinite(nextExpiration)) return;
    const timer = window.setTimeout(
      () => setNow(Date.now()),
      Math.min(Math.max(0, nextExpiration - Date.now()), 2_147_483_647),
    );
    return () => window.clearTimeout(timer);
  }, [now, shares]);

  const effectiveShares = shares.map((share) =>
    (share.status === "active" || share.status === "revoked") &&
    share.expiresAt !== null &&
    share.expiresAt * 1000 <= now
      ? { ...share, status: "expired" as const, publicPath: undefined }
      : share,
  );

  const normalizedQuery = query.trim().toLowerCase();
  const visibleShares = effectiveShares.filter((share) => {
    if (filter !== "all" && share.status !== filter) return false;
    if (
      normalizedQuery &&
      !share.title.toLowerCase().includes(normalizedQuery)
    ) {
      return false;
    }
    return true;
  });

  const filters: Array<{ value: OwnerShareFilter; label: string }> = [
    { value: "all", label: "All" },
    { value: "active", label: "Active" },
    { value: "pending", label: "Pending" },
    { value: "revoked", label: "Revoked" },
    { value: "expired", label: "Expired" },
    { value: "cleanup_pending", label: "Deleting" },
  ];

  const handleQuickCopy = async (share: OwnerShareSummary) => {
    if (!share.publicPath) return;
    const fullURL = new URL(share.publicPath, window.location.origin).href;
    try {
      await navigator.clipboard.writeText(fullURL);
      setCopiedId(share.id);
      window.setTimeout(() => {
        setCopiedId((current) => (current === share.id ? null : current));
      }, 2000);
    } catch {
      // Clipboard unavailable
    }
  };

  return (
    <section className="owner-shares" aria-labelledby="owner-shares-title">
      <div className="owner-shares-heading">
        <div className="owner-shares-title-row">
          <h1 id="owner-shares-title">Your shares</h1>
          <input
            type="search"
            className="library-search"
            aria-label="Search shares"
            placeholder="Search shares..."
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </div>
        <div className="share-filters" aria-label="Filter shares">
          {filters.map(({ value, label }) => (
            <button
              key={value}
              type="button"
              aria-label={label}
              aria-pressed={filter === value}
              onClick={() => setFilter(value)}
            >
              {label}
              <span aria-hidden="true">
                {value === "all"
                  ? shares.length
                  : effectiveShares.filter((share) => share.status === value)
                      .length}
              </span>
            </button>
          ))}
        </div>
      </div>

      {visibleShares.length === 0 ? (
        <div className="owner-shares-empty">
          {normalizedQuery
            ? `No shares matching "${query.trim()}".`
            : `No ${filter === "all" ? "" : `${filter} `}shares yet.`}
        </div>
      ) : (
        <ul className="owner-share-list">
          {visibleShares.map((share) => (
            <li key={share.id} className="share-card-row">
              <NavLink
                className="share-list-entry"
                to={`/shares/${encodeURIComponent(share.id)}`}
                aria-label={share.title}
              >
                <ShareThumbnail
                  key={share.thumbnailFileId}
                  shareID={share.id}
                  fileID={
                    share.status === "cleanup_pending" ||
                    share.status === "pending"
                      ? undefined
                      : share.thumbnailFileId
                  }
                />
                <div className="share-entry-body">
                  <div className="share-entry-top">
                    <h3>{share.title}</h3>
                    <span
                      className={`share-state share-state--${share.status}`}
                    >
                      {share.status}
                    </span>
                  </div>
                  <div className="share-entry-meta">
                    <span>
                      {share.completedFiles}/{share.expectedFiles} files
                    </span>
                    <span>·</span>
                    <span>{formatShareDate(share.expiresAt)}</span>
                  </div>
                </div>
              </NavLink>
              <div className="share-row-actions">
                {share.status === "active" && share.publicPath && (
                  <button
                    type="button"
                    className="btn-copy-inline"
                    onClick={() => handleQuickCopy(share)}
                  >
                    {copiedId === share.id ? "Copied" : "Copy link"}
                  </button>
                )}
                <NavLink
                  className="btn-manage-inline"
                  to={`/shares/${encodeURIComponent(share.id)}`}
                >
                  Manage
                </NavLink>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function formatShareDate(expiresAt: number | null) {
  if (expiresAt === null) return "No expiration";
  return `Expires ${new Date(expiresAt * 1000).toLocaleDateString()}`;
}

function ShareDetail({ onUpdated }: { onUpdated: () => void }) {
  const { id = "" } = useParams();
  const navigate = useNavigate();
  const [share, setShare] = useState<OwnerShare | null>(null);
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [expiration, setExpiration] = useState("");
  const [noExpiration, setNoExpiration] = useState(false);
  const [loadingError, setLoadingError] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [saving, setSaving] = useState(false);
  const [linkFeedback, setLinkFeedback] = useState<
    { kind: "status" | "error"; message: string } | undefined
  >();
  const [rotating, setRotating] = useState(false);
  const [copying, setCopying] = useState(false);
  const [linkExpired, setLinkExpired] = useState(false);
  const [linkUncertain, setLinkUncertain] = useState(false);
  const [changingAccess, setChangingAccess] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFeedback, setDeleteFeedback] = useState("");
  const [cleanupAction, setCleanupAction] = useState<"delete" | "cancel">(
    "delete",
  );
  const [accessFeedback, setAccessFeedback] = useState<
    { kind: "status" | "error"; message: string } | undefined
  >();
  const ownerOperation = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    setShare(null);
    setLoadingError(false);
    setLinkUncertain(false);
    getShare(id, controller.signal)
      .then((loaded) => {
        setShare(loaded);
        setTitle(loaded.title);
        setMessage(loaded.message);
        setNoExpiration(loaded.expiresAt === null);
        setExpiration(toDateTimeLocal(loaded.expiresAt));
      })
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError")) {
          setLoadingError(true);
        }
      });
    return () => controller.abort();
  }, [id]);

  useEffect(() => {
    setLinkExpired(false);
    if (
      (share?.status !== "active" && share?.status !== "revoked") ||
      share.expiresAt === null
    ) {
      return;
    }
    let timer: number | undefined;
    const checkExpiration = () => {
      const remaining = share.expiresAt! * 1000 - Date.now();
      if (remaining <= 0) {
        setLinkExpired(true);
        return;
      }
      timer = window.setTimeout(
        checkExpiration,
        Math.min(remaining, 2_147_483_647),
      );
    };
    checkExpiration();
    return () => window.clearTimeout(timer);
  }, [share?.expiresAt, share?.status]);

  if (loadingError) return <NotFound />;
  if (!share) {
    return (
      <section className="content-page" role="status">
        Loading share...
      </section>
    );
  }

  const save = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (ownerOperation.current) return;
    setSaveError("");
    const update: ShareUpdate = {};
    if (title !== share.title) update.title = title;
    if (message !== share.message) update.message = message;
    const originalExpiration = toDateTimeLocal(share.expiresAt);
    const expirationChanged =
      noExpiration !== (share.expiresAt === null) ||
      (!noExpiration && expiration !== originalExpiration);
    if (expirationChanged) {
      if (noExpiration) {
        update.expiresAt = null;
      } else {
        const expiresAt = new Date(expiration).getTime() / 1000;
        if (!Number.isInteger(expiresAt)) {
          setSaveError("Choose a valid expiration time.");
          return;
        }
        update.expiresAt = expiresAt;
      }
    }
    if (Object.keys(update).length === 0) {
      return;
    }
    ownerOperation.current = true;
    setSaving(true);
    try {
      const updated = await updateShare(id, update);
      setShare(updated);
      setLinkUncertain(false);
      setTitle(updated.title);
      setMessage(updated.message);
      setNoExpiration(updated.expiresAt === null);
      setExpiration(toDateTimeLocal(updated.expiresAt));
      onUpdated();
    } catch {
      setSaveError("The share could not be updated or restored.");
    } finally {
      ownerOperation.current = false;
      setSaving(false);
    }
  };

  const publicURL = share.publicPath
    ? new URL(share.publicPath, window.location.origin).href
    : "";
  const copyLink = async () => {
    if (ownerOperation.current) return;
    ownerOperation.current = true;
    setCopying(true);
    setLinkFeedback(undefined);
    try {
      await navigator.clipboard.writeText(publicURL);
      setLinkFeedback({ kind: "status", message: "Link copied." });
    } catch {
      setLinkFeedback({
        kind: "error",
        message: "The link could not be copied. Select it and copy manually.",
      });
    } finally {
      ownerOperation.current = false;
      setCopying(false);
    }
  };
  const rotateLink = async () => {
    if (ownerOperation.current) return;
    if (
      !window.confirm(
        "Rotate this link? The previous link will stop working immediately.",
      )
    ) {
      return;
    }
    ownerOperation.current = true;
    setLinkFeedback(undefined);
    setRotating(true);
    try {
      const rotated = await rotateShareToken(id);
      setShare((current) => (current ? { ...current, ...rotated } : current));
      setLinkUncertain(false);
      setLinkFeedback({
        kind: "status",
        message: "Link rotated. The previous link no longer works.",
      });
      onUpdated();
    } catch {
      try {
        const current = await getShare(id);
        setShare(current);
        setLinkUncertain(false);
        if (current.publicPath && current.publicPath !== share.publicPath) {
          setLinkFeedback({
            kind: "status",
            message: "Link rotated. The previous link no longer works.",
          });
          onUpdated();
          return;
        }
      } catch {
        setLinkUncertain(true);
        setLinkFeedback({
          kind: "error",
          message:
            "The current link could not be confirmed. Reload before sharing it.",
        });
        return;
      }
      setLinkFeedback({
        kind: "error",
        message: "The link could not be rotated.",
      });
    } finally {
      ownerOperation.current = false;
      setRotating(false);
    }
  };

  const changeAccess = async (status: "active" | "revoked") => {
    if (ownerOperation.current) return;
    if (
      status === "revoked" &&
      !window.confirm(
        "Revoke access? The public link will stop working immediately.",
      )
    ) {
      return;
    }
    ownerOperation.current = true;
    setChangingAccess(true);
    setAccessFeedback(undefined);
    try {
      const access = await setShareAccess(id, status);
      setShare((current) =>
        current
          ? {
              ...current,
              status: access.status,
              publicToken: access.publicToken || undefined,
              publicPath: access.publicPath || undefined,
            }
          : current,
      );
      setLinkUncertain(false);
      setAccessFeedback({
        kind: "status",
        message:
          status === "revoked"
            ? "Access revoked. The public link is now private."
            : "Share reactivated with the same public link.",
      });
      onUpdated();
    } catch {
      try {
        const current = await getShare(id);
        setShare(current);
        setLinkUncertain(false);
        if (current.status === status) {
          setAccessFeedback({
            kind: "status",
            message:
              status === "revoked"
                ? "Access revoked. The public link is now private."
                : "Share reactivated with the same public link.",
          });
          onUpdated();
          return;
        }
      } catch {
        setLinkUncertain(true);
        setAccessFeedback({
          kind: "error",
          message:
            "The current access state could not be confirmed. Reload before sharing this link.",
        });
        return;
      }
      setAccessFeedback({
        kind: "error",
        message: "Share access could not be changed.",
      });
    } finally {
      ownerOperation.current = false;
      setChangingAccess(false);
    }
  };

  const removeShare = async () => {
    if (ownerOperation.current) return;
    const pending = share.status === "pending";
    setCleanupAction(pending ? "cancel" : "delete");
    const confirmation = pending
      ? "Cancel this upload batch? Uploaded portions and completed files will be permanently removed."
      : "Permanently delete this share? Its public link will stop working immediately and its files cannot be recovered.";
    if (!window.confirm(confirmation)) {
      return;
    }
    ownerOperation.current = true;
    setDeleting(true);
    setDeleteFeedback("");
    try {
      const cleanup = await deleteShare(id);
      setShare((current) =>
        current
          ? {
              ...current,
              status: cleanup.status,
              publicToken: undefined,
              publicPath: undefined,
            }
          : current,
      );
      onUpdated();
    } catch {
      try {
        const current = await getShare(id);
        setShare(current);
        if (current.status === "cleanup_pending") {
          onUpdated();
          return;
        }
        setDeleteFeedback(
          pending
            ? "The upload batch could not be canceled."
            : "The share could not be deleted.",
        );
      } catch (error: unknown) {
        if (error instanceof APIError && error.status === 404) {
          onUpdated();
          navigate("/", { replace: true });
          return;
        }
        setDeleteFeedback(
          pending
            ? "The cancellation state could not be confirmed. Return to the dashboard and reload before trying again."
            : "The deletion state could not be confirmed. Return to the dashboard and reload before trying again.",
        );
      }
    } finally {
      ownerOperation.current = false;
      setDeleting(false);
    }
  };

  const displayStatus =
    linkExpired && (share.status === "active" || share.status === "revoked")
      ? "expired"
      : share.status;
  const busy = saving || copying || rotating || changingAccess || deleting;

  return (
    <section className="share-detail">
      <div className="share-detail-top">
        <NavLink className="back-link" to="/">
          ← Back to dashboard
        </NavLink>
        <div className="share-detail-heading">
          <h1>{share.title}</h1>
          <span className={`share-state share-state--${displayStatus}`}>
            {displayStatus}
          </span>
        </div>
      </div>

      <div className="share-detail-grid">
        <ShareFiles
          key={share.id}
          files={share.files}
          completedFiles={share.completedFiles}
          fileURL={
            share.status !== "pending" && displayStatus !== "cleanup_pending"
              ? (fileID) =>
                  `/api/shares/${encodeURIComponent(id)}/files/${encodeURIComponent(fileID)}`
              : undefined
          }
        >
          <div className="share-controls-stack">
            {displayStatus === "expired" && (
              <p className="share-detail-notice">
                This share is private. Choose a future expiration or no
                expiration to restore the same public link during its grace
                period.
              </p>
            )}
            {displayStatus === "revoked" && (
              <p className="share-detail-notice">
                This share is private. Reactivate it before expiration to
                restore the same public link.
              </p>
            )}
            {displayStatus === "cleanup_pending" && (
              <p className="share-detail-notice">
                {cleanupAction === "cancel"
                  ? "Cancellation queued. Uploaded portions and completed files are being removed."
                  : "Deletion queued. The public link is private while files and metadata are removed."}
              </p>
            )}

            {share.publicPath && displayStatus === "active" && (
              <div className="panel-card share-link-panel">
                {!linkUncertain && (
                  <>
                    <label className="field-group">
                      <span>Public link</span>
                      <input
                        className="field-input mono-input"
                        aria-label="Public link"
                        readOnly
                        value={publicURL}
                      />
                    </label>
                    <div className="share-link-actions">
                      <button
                        type="button"
                        className="btn-primary"
                        disabled={busy}
                        onClick={copyLink}
                      >
                        {copying ? "Copying..." : "Copy link"}
                      </button>
                      <a
                        className="btn-secondary open-public-share"
                        href={share.publicPath}
                      >
                        Open public share
                      </a>
                      <button
                        type="button"
                        className="btn-ghost"
                        disabled={busy}
                        onClick={rotateLink}
                      >
                        {rotating ? "Rotating..." : "Rotate link"}
                      </button>
                    </div>
                  </>
                )}
                {linkFeedback && (
                  <p
                    className={
                      linkFeedback.kind === "error"
                        ? "inline-alert"
                        : "inline-status"
                    }
                    role={linkFeedback.kind === "error" ? "alert" : "status"}
                  >
                    {linkFeedback.message}
                  </p>
                )}
              </div>
            )}

            {displayStatus !== "cleanup_pending" && (
              <div className="panel-card">
                <h2>Share settings</h2>
                <form className="share-editor" onSubmit={save}>
                  <label className="field-group">
                    <span>Title</span>
                    <input
                      className="field-input"
                      value={title}
                      maxLength={255}
                      onChange={(event) => setTitle(event.target.value)}
                    />
                  </label>
                  <label className="field-group">
                    <span>Message</span>
                    <textarea
                      className="field-input"
                      value={message}
                      maxLength={4000}
                      rows={4}
                      onChange={(event) => setMessage(event.target.value)}
                    />
                  </label>
                  <label className="field-group">
                    <span>Expiration</span>
                    <input
                      className="field-input"
                      type="datetime-local"
                      value={expiration}
                      disabled={noExpiration}
                      required={!noExpiration}
                      onChange={(event) => setExpiration(event.target.value)}
                    />
                  </label>
                  <label className="checkbox-field">
                    <input
                      type="checkbox"
                      checked={noExpiration}
                      onChange={(event) =>
                        setNoExpiration(event.target.checked)
                      }
                    />
                    No expiration
                  </label>
                  {saveError && (
                    <p className="inline-alert" role="alert">
                      {saveError}
                    </p>
                  )}
                  <button type="submit" className="btn-primary" disabled={busy}>
                    {saving ? "Saving..." : "Save changes"}
                  </button>
                </form>

                <div className="danger-section">
                  {(displayStatus === "active" ||
                    displayStatus === "revoked") && (
                    <div className="share-access-actions">
                      {!linkUncertain && (
                        <button
                          type="button"
                          className="btn-secondary"
                          disabled={busy}
                          onClick={() =>
                            changeAccess(
                              displayStatus === "active" ? "revoked" : "active",
                            )
                          }
                        >
                          {changingAccess
                            ? "Updating access..."
                            : displayStatus === "active"
                              ? "Revoke access"
                              : "Reactivate share"}
                        </button>
                      )}
                      {accessFeedback && (
                        <p
                          className={
                            accessFeedback.kind === "error"
                              ? "inline-alert"
                              : "inline-status"
                          }
                          role={
                            accessFeedback.kind === "error" ? "alert" : "status"
                          }
                        >
                          {accessFeedback.message}
                        </p>
                      )}
                    </div>
                  )}

                  <div className="share-delete-actions">
                    <button
                      type="button"
                      className="btn-danger-outline"
                      disabled={busy}
                      onClick={removeShare}
                    >
                      {deleting
                        ? share.status === "pending"
                          ? "Canceling..."
                          : "Deleting..."
                        : share.status === "pending"
                          ? "Cancel upload batch"
                          : "Permanently delete share"}
                    </button>
                    {deleteFeedback && (
                      <p className="inline-alert" role="alert">
                        {deleteFeedback}
                      </p>
                    )}
                  </div>
                </div>
              </div>
            )}
          </div>
        </ShareFiles>
      </div>
    </section>
  );
}

function toDateTimeLocal(expiresAt: number | null) {
  if (expiresAt === null) return "";
  const date = new Date(expiresAt * 1000);
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

function About() {
  return (
    <section className="content-page">
      <div className="panel-card about-card">
        <div className="eyebrow">Self-hosted homelab sharing</div>
        <h1>Reliable uploads, even when the connection is not.</h1>
        <p className="muted-copy">
          Easy Media Share sends files in resumable chunks over tus, keeps
          completed data on your own filesystem, records ownership in SQLite,
          and supports native OS sharing via the <code>ems</code> CLI.
        </p>
      </div>
    </section>
  );
}

function PublicApp({
  theme,
  onToggleTheme,
}: {
  theme: Theme;
  onToggleTheme: () => void;
}) {
  return (
    <div className="app-shell public-shell">
      <header className="topbar public-topbar">
        <span className="brand">
          <span className="brand-mark" aria-hidden="true">
            EMS
          </span>
          <span>Easy Media Share</span>
        </span>
        <button
          type="button"
          className="theme-toggle"
          onClick={onToggleTheme}
          aria-label={
            theme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
        >
          {theme === "dark" ? "Light" : "Dark"}
        </button>
      </header>
      <main className="main-container public-container">
        <Routes>
          <Route path="s/:token" element={<PublicSharePage />} />
          <Route path="*" element={<PublicNotFound />} />
        </Routes>
      </main>
    </div>
  );
}

function PublicSharePage() {
  const { token = "" } = useParams();
  const [share, setShare] = useState<PublicShare | null>(null);
  const [missing, setMissing] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    setShare(null);
    setMissing(false);
    getPublicShare(token, controller.signal)
      .then(setShare)
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError")) {
          setMissing(true);
        }
      });
    return () => controller.abort();
  }, [token]);

  if (missing) {
    return <PublicNotFound />;
  }
  if (!share) {
    return (
      <section className="content-page" role="status">
        Loading shared files...
      </section>
    );
  }
  return (
    <section className="public-share">
      <div className="public-share-heading">
        <div>
          <div className="eyebrow">Shared files</div>
          <h1>{share.title}</h1>
          {share.message && <p className="public-message">{share.message}</p>}
        </div>
        <a
          className="btn-primary download-all"
          href={publicDownloadAllURL(token)}
        >
          Download all files
        </a>
      </div>
      <ShareFiles
        key={token}
        files={share.files}
        fileURL={(fileID) => publicFileURL(token, fileID)}
      />
    </section>
  );
}

function PublicNotFound() {
  return (
    <section className="content-page">
      <div className="panel-card about-card">
        <div className="eyebrow">404</div>
        <h1>This share is not available.</h1>
      </div>
    </section>
  );
}

function NotFound() {
  return (
    <section className="content-page">
      <div className="panel-card about-card">
        <div className="eyebrow">404</div>
        <h1>This route does not exist.</h1>
        <NavLink className="back-link" to="/">
          Return to the dashboard
        </NavLink>
      </div>
    </section>
  );
}
