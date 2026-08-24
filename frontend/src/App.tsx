import { useEffect, useRef, useState } from "react";
import { NavLink, Route, Routes, useLocation, useParams } from "react-router";
import Uppy from "@uppy/core";
import Dashboard from "@uppy/react/dashboard";
import Tus from "@uppy/tus";
import "@uppy/core/css/style.min.css";
import "@uppy/dashboard/css/style.min.css";
import {
  getCurrentUser,
  getPublicShare,
  getUploadConfig,
  publicDownloadAllURL,
  publicFileURL,
  type CurrentUser,
  type OwnerShare,
  type PublicShare,
  type UploadConfig,
} from "./api";
import {
  prepareShareUpload,
  publishedShareFor,
  type ShareUploadMeta,
} from "./shareUpload";

type ServerStatus = "checking" | "online" | "offline";

export function App() {
  const location = useLocation();
  if (location.pathname.startsWith("/s/")) {
    return <PublicApp />;
  }
  return <OwnerApp />;
}

function OwnerApp() {
  const [serverStatus, setServerStatus] = useState<ServerStatus>("checking");
  const [currentUser, setCurrentUser] = useState<CurrentUser | null>(null);
  const [uploadConfig, setUploadConfig] = useState<UploadConfig | null>(null);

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

  return (
    <div className="app-shell">
      <header className="topbar">
        <NavLink className="brand" to="/" aria-label="Easy Media Share home">
          <span className="brand-mark" aria-hidden="true">
            EMS
          </span>
          <span>Easy Media Share</span>
        </NavLink>

        <nav aria-label="Primary navigation">
          <NavLink to="/" end>
            Dashboard
          </NavLink>
          <NavLink to="/about">About</NavLink>
        </nav>

        <div className="account-area">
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

      <main>
        <Routes>
          <Route
            index
            element={
              <Home currentUser={currentUser} uploadConfig={uploadConfig} />
            }
          />
          <Route path="about" element={<About />} />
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
  currentUser,
  uploadConfig,
}: {
  currentUser: CurrentUser | null;
  uploadConfig: UploadConfig | null;
}) {
  return (
    <section className="dashboard">
      <div className="eyebrow">
        {currentUser
          ? `Signed in as ${currentUser.displayName}`
          : "Your files. Your infrastructure."}
      </div>
      <h1>Share without handing your files to someone else.</h1>
      <p className="intro">
        A private control room for publishing media, files, and static sites
        from your homelab.
      </p>

      {uploadConfig ? (
        <UploadArea config={uploadConfig} />
      ) : (
        <div className="upload-loading" role="status">
          Preparing secure uploads...
        </div>
      )}

      <div className="status-grid">
        <article>
          <span>01</span>
          <h2>Upload</h2>
          <p>Resumable transfers built for desktop and mobile connections.</p>
        </article>
        <article>
          <span>02</span>
          <h2>Control</h2>
          <p>
            Choose expiration, passwords, and exactly what visitors can access.
          </p>
        </article>
        <article>
          <span>03</span>
          <h2>Share</h2>
          <p>
            Send one clean link while the original files stay on your hardware.
          </p>
        </article>
      </div>
    </section>
  );
}

function UploadArea({ config }: { config: UploadConfig }) {
  const [published, setPublished] = useState<OwnerShare | null>(null);
  const [publishError, setPublishError] = useState(false);
  const activeShareID = useRef<string | null>(null);
  const [uppy] = useState(() =>
    new Uppy<ShareUploadMeta, Record<string, never>>({
      autoProceed: false,
      restrictions: {
        maxFileSize: config.maxFileSize,
        maxTotalFileSize: config.maxDropSize,
        maxNumberOfFiles: config.maxFilesPerDrop,
      },
    }).use(Tus, {
      endpoint: "/api/uploads/",
      chunkSize: config.chunkSize,
      retryDelays: [0, 1000, 3000, 5000, 10000],
    }),
  );

  useEffect(() => {
    const prepare = async (fileIDs: string[]) => {
      setPublished(null);
      setPublishError(false);
      activeShareID.current = await prepareShareUpload(uppy, fileIDs);
    };
    const onComplete = (result: {
      successful?: readonly unknown[];
      failed?: readonly unknown[];
    }) => {
      void publishedShareFor(result, activeShareID.current)
        .then(setPublished)
        .catch(() => setPublishError(true));
    };
    uppy.addPreProcessor(prepare);
    uppy.on("complete", onComplete);
    return () => {
      uppy.removePreProcessor(prepare);
      uppy.off("complete", onComplete);
      uppy.destroy();
    };
  }, [uppy]);

  return (
    <section className="upload-area" aria-label="Upload files">
      <Dashboard
        uppy={uppy}
        height={360}
        proudlyDisplayPoweredByUppy={false}
        hideProgressDetails={false}
        note={`Up to ${config.maxFilesPerDrop} files per drop. Transfers can be paused and resumed.`}
      />
      {published?.publicPath && (
        <p className="upload-complete" role="status">
          Share ready: <a href={published.publicPath}>{published.publicPath}</a>
        </p>
      )}
      {publishError && (
        <p className="upload-error" role="alert">
          Upload completed, but the share link could not be loaded. Refresh to
          check its status.
        </p>
      )}
    </section>
  );
}

function About() {
  return (
    <section className="content-page">
      <div className="eyebrow">Stage 3</div>
      <h1>Reliable uploads, even when the connection is not.</h1>
      <p>
        Easy Media Share sends files in resumable chunks, keeps completed data
        on your filesystem, and records ownership in SQLite. Authentication
        remains at the edge with Authentik.
      </p>
    </section>
  );
}

function PublicApp() {
  return (
    <div className="app-shell public-shell">
      <header className="topbar public-topbar">
        <span className="brand">
          <span className="brand-mark" aria-hidden="true">
            EMS
          </span>
          <span>Easy Media Share</span>
        </span>
      </header>
      <main>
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
      <div className="eyebrow">Shared files</div>
      <div className="public-share-heading">
        <h1>{share.title}</h1>
        <a className="download-all" href={publicDownloadAllURL(token)}>
          Download all files
        </a>
      </div>
      {share.message && <p className="intro">{share.message}</p>}
      <ul className="public-file-list">
        {share.files.map((file) => (
          <li key={file.id}>
            <a href={publicFileURL(token, file.id)} aria-label={file.name}>
              <strong>{file.name}</strong>
              <span>
                {file.contentType} · {formatBytes(file.sizeBytes)}
              </span>
            </a>
          </li>
        ))}
      </ul>
    </section>
  );
}

function PublicNotFound() {
  return (
    <section className="content-page">
      <div className="eyebrow">404</div>
      <h1>This share is not available.</h1>
    </section>
  );
}

function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  if (bytes < 1024 * 1024 * 1024) {
    return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  }
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GiB`;
}

function NotFound() {
  return (
    <section className="content-page">
      <div className="eyebrow">404</div>
      <h1>This route does not exist.</h1>
      <NavLink className="text-link" to="/">
        Return to the dashboard
      </NavLink>
    </section>
  );
}
