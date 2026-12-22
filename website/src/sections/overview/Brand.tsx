import { Icon } from "@/components/Icon";

export function Brand({ href = "#top" }: { href?: string } = {}) {
  return (
    <a className="brand" href={href}>
      <Icon name="mark" className="" />
      Chomage
    </a>
  );
}
