import { lazy, Suspense, type ReactNode } from "react";
import { useParams } from "react-router";
import { LoadingScreen } from "../components/common/LoadingScreen";

export const HomePage = lazy(() =>
  import("../pages/HomePage").then((m) => ({ default: m.HomePage })),
);
export const SubscriptionsPage = lazy(() =>
  import("../pages/SubscriptionsPage").then((m) => ({
    default: m.SubscriptionsPage,
  })),
);
export const PopularPage = lazy(() =>
  import("../pages/PopularPage").then((m) => ({ default: m.PopularPage })),
);
export const SearchPage = lazy(() =>
  import("../pages/SearchPage").then((m) => ({ default: m.SearchPage })),
);
export const BookshelfPage = lazy(() =>
  import("../pages/BookshelfPage").then((m) => ({ default: m.BookshelfPage })),
);
export const RecentlyReadPage = lazy(() =>
  import("../pages/RecentlyReadPage").then((m) => ({
    default: m.RecentlyReadPage,
  })),
);
export const DownloadManagerPage = lazy(() =>
  import("../pages/DownloadManagerPage").then((m) => ({
    default: m.DownloadManagerPage,
  })),
);
export const GalleryDetailPage = lazy(() =>
  import("../pages/GalleryDetailPage").then((m) => ({
    default: m.GalleryDetailPage,
  })),
);
const ReaderPage = lazy(() =>
  import("../pages/ReaderPage").then((m) => ({ default: m.ReaderPage })),
);
export const SettingsPage = lazy(() =>
  import("../pages/SettingsPage").then((m) => ({ default: m.SettingsPage })),
);
export const LoginPage = lazy(() =>
  import("../pages/LoginPage").then((m) => ({ default: m.LoginPage })),
);
export const SetupPage = lazy(() =>
  import("../pages/SetupPage").then((m) => ({ default: m.SetupPage })),
);
export const NotFoundPage = lazy(() =>
  import("../pages/NotFoundPage").then((m) => ({
    default: m.NotFoundPage,
  })),
);

export function LazyPage({ children }: { children: ReactNode }) {
  return <Suspense fallback={<LoadingScreen />}>{children}</Suspense>;
}

export function ReaderLoading() {
  return <LoadingScreen message="正在加载漫画…" />;
}

// Remount the reader when the gallery changes so all reader state (frozen page
// snapshot, resume target, fullscreen) resets cleanly.
export function ReaderRoute() {
  const { id, token } = useParams<{ id: string; token: string }>();
  return <ReaderPage key={`${id}:${token}`} />;
}

// The detail page owns child state (download preparation, torrent dialog,
// thumbnail grid page). Remount it when the route's gallery changes so those
// controls can never leak into the next gallery.
export function GalleryDetailRoute() {
  const { id, token } = useParams<{ id: string; token: string }>();
  return <GalleryDetailPage key={`${id}:${token}`} />;
}
