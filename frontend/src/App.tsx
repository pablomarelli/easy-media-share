import { useEffect, useState } from "react";
import { NavLink, Route, Routes } from "react-router";
import { getCurrentUser, type CurrentUser } from "./api";

type ServerStatus = "checking" | "online" | "offline";

export function App() {
  const [serverStatus, setServerStatus] = useState<ServerStatus>("checking");
  const [currentUser, setCurrentUser] = useState<CurrentUser | null>(null);

  useEffect(() => {
    const controller = new AbortController();

    getCurrentUser(controller.signal)
      .then((user) => {
        setCurrentUser(user);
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
          <Route index element={<Dashboard currentUser={currentUser} />} />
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

function Dashboard({ currentUser }: { currentUser: CurrentUser | null }) {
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

      <div className="drop-preview" aria-label="Upload area preview">
        <div className="drop-preview__icon" aria-hidden="true">
          +
        </div>
        <div>
          <strong>Upload workflow arrives in Stage 3</strong>
          <span>The application shell and API connection are ready.</span>
        </div>
      </div>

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

function About() {
  return (
    <section className="content-page">
      <div className="eyebrow">Stage 2</div>
      <h1>Identity at the edge, ownership in the application.</h1>
      <p>
        Authentik owns the login session. Easy Media Share validates the
        forwarded identity and keeps its own user and ownership records in
        SQLite.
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
