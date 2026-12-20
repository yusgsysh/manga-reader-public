import { useEffect, useRef, useState } from "react";
import { Trash } from "@phosphor-icons/react";
import { Button } from "@cloudflare/kumo";
import {
  useRecentlyRead,
  useCleanupReadingProgress,
} from "../hooks/gallery/useRecentlyRead";
import { BookshelfGrid } from "../components/gallery/BookshelfGrid";
import { GalleryGridSkeleton } from "../components/gallery/GallerySkeleton";
import { InfiniteScrollTrigger } from "../components/common/InfiniteScrollTrigger";
import { EmptyState } from "../components/common/EmptyState";
import { ErrorState } from "../components/common/ErrorState";
import { ConfirmDialog, PageHeader } from "../components/ui";
import { useLastListRoute } from "../hooks/useLastListRoute";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

export function RecentlyReadPage() {
  useLastListRoute("/recently-read");
  useDocumentTitle("阅读历史");
  const {
    items,
    isLoading,
    error,
    refetch,
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = useRecentlyRead();
  const cleanup = useCleanupReadingProgress();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const cleanupFiredRef = useRef(false);

  // 访问页面时清理 30 天以前的阅读记录（仅触发一次）。
  useEffect(() => {
    if (cleanupFiredRef.current) return;
    cleanupFiredRef.current = true;
    cleanup.mutate(30);
  }, [cleanup]);

  const clearButton = (
    <Button
      variant="secondary-destructive"
      onClick={() => setConfirmOpen(true)}
    >
      <Trash className="size-4" weight="bold" aria-hidden />
      清理记录
    </Button>
  );

  return (
    <div>
      <PageHeader
        title="阅读历史"
        description="最近读过的画廊，按阅读时间排序。"
        actions={items.length > 0 ? clearButton : undefined}
      />
      {isLoading ? (
        <GalleryGridSkeleton count={8} />
      ) : error ? (
        <ErrorState message="加载最近阅读失败" onRetry={() => refetch()} />
      ) : items.length === 0 ? (
        <EmptyState
          message="还没有阅读记录"
          actionLabel="浏览首页"
          actionTo="/"
        />
      ) : (
        <>
          <BookshelfGrid items={items} />
          <InfiniteScrollTrigger
            hasNextPage={!!hasNextPage}
            isFetchingNextPage={isFetchingNextPage}
            isFetchNextPageError={isFetchNextPageError}
            fetchNextPage={() => fetchNextPage()}
          />
        </>
      )}

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="删除所有阅读记录"
        description="确定要删除全部阅读记录吗？此操作无法撤销。"
        confirmLabel="删除"
        destructive
        loading={cleanup.isPending}
        onConfirm={() => {
          cleanup.mutate(0);
          setConfirmOpen(false);
        }}
      />
    </div>
  );
}
