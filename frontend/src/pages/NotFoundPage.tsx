import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/ui";

export function NotFoundPage() {
  return (
    <div>
      <PageHeader title="页面不存在" />
      <EmptyState
        message="找不到这个页面，可能是链接有误或内容已移动。"
        actionLabel="返回首页"
        actionTo="/"
      />
    </div>
  );
}
