import { useState } from "react";

export function ShareThumbnail({
  shareID,
  fileID,
}: {
  shareID: string;
  fileID?: string;
}) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="share-thumbnail" aria-hidden="true">
      {fileID && !failed ? (
        <img
          src={`/api/shares/${encodeURIComponent(shareID)}/files/${encodeURIComponent(fileID)}?thumbnail=1`}
          alt=""
          width={80}
          height={64}
          loading="lazy"
          decoding="async"
          onError={() => setFailed(true)}
        />
      ) : (
        <svg
          width="24"
          height="28"
          viewBox="0 0 24 28"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
        >
          <path d="M5 2h9l5 5v19H5z" />
          <path d="M14 2v6h5M8 14h8M8 19h8" />
        </svg>
      )}
    </span>
  );
}
