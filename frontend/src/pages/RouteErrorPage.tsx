import { ErrorState } from "../components/common/ErrorState";

export function RouteErrorPage() {
  return (
    <div className="flex min-h-dvh items-center justify-center bg-kumo-base px-4">
      <ErrorState
        message="页面加载失败"
        onRetry={() => window.location.assign("/")}
      />
    </div>
  );
}
