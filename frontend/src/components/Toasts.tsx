export interface Toast { id: number; kind: 'ok' | 'error'; title: string; text: string }

/** Уведомления о результате каждого действия: что изменилось или почему не выполнено. */
export function Toasts({ toasts, onClose }: { toasts: Toast[]; onClose: (id: number) => void }) {
  return (
    <div className="toasts" aria-live="polite">
      {toasts.map(t => (
        <div key={t.id} className={`toast ${t.kind}`} onClick={() => onClose(t.id)}>
          <b>{t.kind === 'error' ? '⛔ ' : '✅ '}{t.title}</b>
          <div>{t.text}</div>
        </div>
      ))}
    </div>
  )
}
