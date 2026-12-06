import { useEffect, useRef, useState, type FormEvent, type RefObject } from 'react';
import styles from './ActionDialogModal.module.css';

export type ActionDialogState =
  | {
    kind: 'confirm';
    title: string;
    message: string;
    confirmLabel?: string;
    cancelLabel?: string;
    danger?: boolean;
  }
  | {
    kind: 'prompt';
    title: string;
    message?: string;
    defaultValue: string;
    placeholder?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    multiline?: boolean;
    readOnly?: boolean;
  };

type ActionDialogModalProps = {
  dialog: ActionDialogState | null;
  modalRef: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm: (value?: string) => void;
};

export function ActionDialogModal({
  dialog,
  modalRef,
  onCancel,
  onConfirm,
}: ActionDialogModalProps) {
  if (!dialog) {
    return null;
  }

  return (
    <ActionDialogBody
      key={`${dialog.kind}:${dialog.title}:${dialog.kind === 'prompt' ? dialog.defaultValue : dialog.message}`}
      dialog={dialog}
      modalRef={modalRef}
      onCancel={onCancel}
      onConfirm={onConfirm}
    />
  );
}

type ActionDialogBodyProps = {
  dialog: ActionDialogState;
  modalRef: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm: (value?: string) => void;
};

function ActionDialogBody({
  dialog,
  modalRef,
  onCancel,
  onConfirm,
}: ActionDialogBodyProps) {
  const [value, setValue] = useState(dialog.kind === 'prompt' ? dialog.defaultValue : '');
  const inputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    if (dialog.kind !== 'prompt') {
      return;
    }
    const target = dialog.multiline ? textareaRef.current : inputRef.current;
    if (!target) {
      return;
    }
    target.focus();
    if (dialog.readOnly) {
      target.select();
    }
  }, [dialog]);

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (dialog.kind === 'prompt') {
      onConfirm(value);
      return;
    }
    onConfirm();
  };

  return (
    <div className={styles.shell} role="dialog" aria-label={dialog.title} aria-modal="true">
      <button className={styles.backdrop} onClick={onCancel} type="button" aria-label={`关闭${dialog.title}`} />
      <section className={`${styles.card} panel-elevated`} ref={modalRef} tabIndex={-1}>
        <header className={styles.head}>
          <h3>{dialog.title}</h3>
        </header>
        {dialog.message ? <p className={styles.message}>{dialog.message}</p> : null}
        <form className={styles.form} onSubmit={handleSubmit}>
          {dialog.kind === 'prompt' ? (
            dialog.multiline ? (
              <textarea
                ref={textareaRef}
                className={styles.textarea}
                value={value}
                onChange={(event) => setValue(event.target.value)}
                placeholder={dialog.placeholder}
                readOnly={dialog.readOnly}
                rows={4}
              />
            ) : (
              <input
                ref={inputRef}
                className={styles.input}
                value={value}
                onChange={(event) => setValue(event.target.value)}
                placeholder={dialog.placeholder}
                readOnly={dialog.readOnly}
                type="text"
              />
            )
          ) : null}
          <div className={styles.actions}>
            {dialog.kind === 'prompt' && dialog.readOnly ? (
              <button className="primary-btn" type="submit">
                {dialog.confirmLabel ?? '关闭'}
              </button>
            ) : (
              <>
                <button className="ghost-btn" onClick={onCancel} type="button">
                  {dialog.cancelLabel ?? '取消'}
                </button>
                <button
                  className={dialog.kind === 'confirm' && dialog.danger ? `ghost-btn ${styles.dangerBtn}` : 'primary-btn'}
                  type="submit"
                >
                  {dialog.confirmLabel ?? '确认'}
                </button>
              </>
            )}
          </div>
        </form>
      </section>
    </div>
  );
}
