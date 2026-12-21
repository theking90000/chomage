export function Kicker({
  number,
  children,
}: {
  number: string;
  children: string;
}) {
  return (
    <div className="kicker">
      <span className="num">{number}</span>
      {children}
    </div>
  );
}
