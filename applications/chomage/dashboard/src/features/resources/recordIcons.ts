import {
  Activity,
  ArrowDownToLine,
  BookMarked,
  Database,
  Film,
  Fingerprint,
  MessageSquare,
  Monitor,
  MonitorPlay,
  Package,
  PanelsTopLeft,
  Radio,
  Route,
  Smartphone,
  Tv,
  type LucideIcon,
} from 'lucide-react'

const icons: Record<string, LucideIcon> = {
  ArrowDownToLine,
  BookMarked,
  Database,
  Film,
  Fingerprint,
  MessageSquare,
  Monitor,
  MonitorPlay,
  Package,
  PanelsTopLeft,
  Radio,
  Route,
  Smartphone,
  Tv,
}

export function recordIcon(name?: string) {
  return name && Object.hasOwn(icons, name) ? (icons[name] ?? Activity) : Activity
}
