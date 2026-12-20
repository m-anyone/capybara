import { Button, Spinner } from "@heroui/react";

interface Props {
  error: string;
  onRetry: () => void;
}

export function SessionScreen({ error, onRetry }: Props) {
  return (
    <main className="flex min-h-dvh flex-col items-center justify-center gap-4 bg-background p-6 text-center">
      {error ? (
        <>
          <p role="alert" className="text-danger">{error}</p>
          <Button size="lg" onPress={onRetry}>重试</Button>
        </>
      ) : (
        <p role="status" className="flex flex-col items-center gap-3 text-sm text-muted">
          <Spinner size="xl" aria-hidden />
          正在连接路由器...
        </p>
      )}
    </main>
  );
}
