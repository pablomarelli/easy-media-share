import { useEffect, useState } from "react";
import { NavLink, Route, Routes } from "react-router";
import Uppy from "@uppy/core";
import Dashboard from "@uppy/react/dashboard";
import Tus from "@uppy/tus";
import "@uppy/core/css/style.min.css";
import "@uppy/dashboard/css/style.min.css";
import {
  getCurrentUser,
  getUploadConfig,
  type CurrentUser,
  type UploadConfig,
} from "./api";

type ServerStatus = "checking" | "online" | "offline";

export function App() {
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
  const [completed, setCompleted] = useState(0);
  const [uppy] = useState(() =>
    new Uppy({
      autoProceed: false,
      meta: { batchId: createBatchID() },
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
    const onComplete = () => setCompleted(uppy.getFiles().length);
    uppy.on("complete", onComplete);
    return () => {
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
      {completed > 0 && (
        <p className="upload-complete" role="status">
          {completed} {completed === 1 ? "file" : "files"} uploaded. Public
          links arrive in Stage 4.
        </p>
      )}
    </section>
  );
}

function createBatchID() {
  return (
    globalThis.crypto?.randomUUID?.() ??
    `${Date.now()}-${Math.random().toString(16).slice(2)}`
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
