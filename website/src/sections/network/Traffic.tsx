// Endpoints sit behind the server faces in both layouts.
export function Traffic() {
  return (
    <>
      {[false, true].map((compact) => (
        <svg
          key={String(compact)}
          aria-hidden="true"
          className={compact ? "routes compact" : "routes wide"}
          viewBox="0 0 1000 500"
          preserveAspectRatio="none"
        >
          {[false, true].map((mirror) => (
            <g
              key={String(mirror)}
              transform={mirror ? "translate(1000 0) scale(-1 1)" : undefined}
            >
              {["wire", "signal", "return"].map((name) => (
                <path
                  key={name}
                  pathLength="100"
                  className={name}
                  d={
                    compact
                      ? "M200 156 C200 300 270 374 496 374"
                      : "M154 238 C316 238 262 394 500 394"
                  }
                />
              ))}
            </g>
          ))}
        </svg>
      ))}
    </>
  );
}
