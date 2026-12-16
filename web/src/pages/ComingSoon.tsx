export function ComingSoon({ title }: { title: string }) {
  return (
    <div className="page">
      <h1 className="title">{title}</h1>
      <p className="muted">Coming soon. Until then, use the CLI.</p>
    </div>
  );
}
