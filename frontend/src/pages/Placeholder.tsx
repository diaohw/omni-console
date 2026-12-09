import { Wrench } from "lucide-react";

interface Props {
  title: string;
}

export default function PlaceholderPage({ title }: Props) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-4 p-8">
      <span className="flex h-16 w-16 items-center justify-center rounded-2xl bg-primary/10">
        <Wrench className="h-8 w-8 text-primary-light" />
      </span>
      <div className="text-center">
        <h2 className="text-xl font-semibold text-content">{title}</h2>
        <p className="mt-1 text-sm text-content-muted">该能力域将在后续阶段实现</p>
      </div>
    </div>
  );
}
