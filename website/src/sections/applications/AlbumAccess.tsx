import { useEffect, useState } from "react";
import { useMotion } from "@/components/Motion";

const options = ["Private", "Public"] as const;
type Access = (typeof options)[number];

export function AlbumAccess() {
  const { paused } = useMotion();
  const [desired, setDesired] = useState<Access>("Private");
  const [observed, setObserved] = useState<Access>("Private");
  const [updating, setUpdating] = useState(false);
  const busy = desired !== observed;

  useEffect(() => {
    if (!busy) return;

    const check = window.setTimeout(() => setUpdating(true), 820);
    const apply = window.setTimeout(() => {
      setObserved(desired);
      setUpdating(false);
    }, 1660);

    return () => {
      window.clearTimeout(check);
      window.clearTimeout(apply);
    };
  }, [busy, desired]);

  function choose(access: Access) {
    if (access === desired) return;
    setUpdating(false);
    setDesired(access);
    if (paused) setObserved(access);
  }

  return (
    <div className="business">
      <div className="businessTitle">
        <span className="kicker">Inside an app · Concept</span>
        <h3>Family photo album</h3>
      </div>
      <div className={busy ? "businessFlow busy" : "businessFlow"}>
        <div>
          <small id="access-label">Your choice</small>
          <div className="switch" role="group" aria-labelledby="access-label">
            {options.map((access) => (
              <button
                key={access}
                aria-pressed={desired === access}
                onClick={() => choose(access)}
              >
                {access}
              </button>
            ))}
          </div>
        </div>
        <i aria-hidden="true" className="line" />
        <div>
          <i className="icon obj5" aria-hidden="true" />
          <b>{busy ? (updating ? "Updating…" : "Checking…") : "Photo app"}</b>
        </div>
        <i aria-hidden="true" className="line" />
        <div role="status" aria-atomic="true">
          <small>Album access</small>
          <b className="pill">
            <i className="dot" />
            {observed}
          </b>
        </div>
      </div>
    </div>
  );
}
