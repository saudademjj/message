import { useCallback, useEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';
import type { ActionDialogState } from '../components/ActionDialogModal';

export type ConfirmDialogOptions = {
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
};

export type PromptDialogOptions = {
  title: string;
  message?: string;
  defaultValue?: string;
  placeholder?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  multiline?: boolean;
  readOnly?: boolean;
};

export type ActionDialogRequester = {
  requestConfirm: (options: ConfirmDialogOptions) => Promise<boolean>;
  requestPrompt: (options: PromptDialogOptions) => Promise<string | null>;
};

type PendingResolver =
  | { kind: 'confirm'; resolve: (confirmed: boolean) => void }
  | { kind: 'prompt'; resolve: (value: string | null) => void };

export type UseActionDialogResult = ActionDialogRequester & {
  dialog: ActionDialogState | null;
  dialogModalRef: RefObject<HTMLElement | null>;
  cancelDialog: () => void;
  confirmDialog: (value?: string) => void;
};

export function useActionDialog(): UseActionDialogResult {
  const [dialog, setDialog] = useState<ActionDialogState | null>(null);
  const dialogModalRef = useRef<HTMLElement | null>(null);
  const resolverRef = useRef<PendingResolver | null>(null);

  const settlePendingAsCancelled = useCallback(() => {
    const pending = resolverRef.current;
    resolverRef.current = null;
    if (!pending) {
      return;
    }
    if (pending.kind === 'confirm') {
      pending.resolve(false);
    } else {
      pending.resolve(null);
    }
  }, []);

  useEffect(() => () => {
    settlePendingAsCancelled();
  }, [settlePendingAsCancelled]);

  const requestConfirm = useCallback((options: ConfirmDialogOptions): Promise<boolean> => {
    settlePendingAsCancelled();
    return new Promise<boolean>((resolve) => {
      resolverRef.current = { kind: 'confirm', resolve };
      setDialog({
        kind: 'confirm',
        title: options.title,
        message: options.message,
        confirmLabel: options.confirmLabel,
        cancelLabel: options.cancelLabel,
        danger: options.danger,
      });
    });
  }, [settlePendingAsCancelled]);

  const requestPrompt = useCallback((options: PromptDialogOptions): Promise<string | null> => {
    settlePendingAsCancelled();
    return new Promise<string | null>((resolve) => {
      resolverRef.current = { kind: 'prompt', resolve };
      setDialog({
        kind: 'prompt',
        title: options.title,
        message: options.message,
        defaultValue: options.defaultValue ?? '',
        placeholder: options.placeholder,
        confirmLabel: options.confirmLabel,
        cancelLabel: options.cancelLabel,
        multiline: options.multiline,
        readOnly: options.readOnly,
      });
    });
  }, [settlePendingAsCancelled]);

  const cancelDialog = useCallback(() => {
    setDialog(null);
    settlePendingAsCancelled();
  }, [settlePendingAsCancelled]);

  const confirmDialog = useCallback((value?: string) => {
    const pending = resolverRef.current;
    resolverRef.current = null;
    setDialog(null);
    if (!pending) {
      return;
    }
    if (pending.kind === 'confirm') {
      pending.resolve(true);
    } else {
      pending.resolve(value ?? '');
    }
  }, []);

  return {
    dialog,
    dialogModalRef,
    requestConfirm,
    requestPrompt,
    cancelDialog,
    confirmDialog,
  };
}
