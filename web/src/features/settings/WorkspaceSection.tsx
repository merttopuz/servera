import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { ImagePlus } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/Button";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { DoneButton } from "@/components/ui/DoneButton";
import { Field, Input } from "@/components/ui/Input";
import { api, errorMessage } from "@/lib/api";
import { useFlash } from "@/lib/motion";
import { keys, useProjects } from "@/lib/queries";
import type { Workspace } from "@/lib/types";
import { setCurrentWorkspace, useWorkspace } from "@/lib/workspace";

const card =
  "rounded-[18px] bg-surface-2/60 p-5 shadow-[inset_0_0_0_1px_var(--border)]";

/**
 * Settings → Workspace → General (ADR 0042): the current workspace's logo and name, and deleting it.
 * Owners and admins see it; the bar's menu leads here.
 */
export function WorkspaceSection({ workspace }: { workspace: Workspace }) {
  // One level deeper than other panes, as Account: Settings hides a pane's own section heading, and
  // these sections keep theirs.
  return (
    <div>
      <div className="flex flex-col gap-10">
        <section>
          <Heading title="Logo">
            Square, shown next to the name in the bar. Any image is cropped to
            its centre.
          </Heading>
          <LogoCard workspace={workspace} />
        </section>
        <section>
          <Heading title="Name" />
          <NameCard key={workspace.id} workspace={workspace} />
        </section>
        {workspace.role === "owner" && (
          <section>
            <Heading title="Delete Workspace" />
            <DeleteCard workspace={workspace} />
          </section>
        )}
      </div>
    </div>
  );
}

function Heading({
  title,
  children,
}: {
  title: string;
  children?: React.ReactNode;
}) {
  return (
    <div className="mb-4">
      <h3 className="text-[16px] font-semibold tracking-tight">{title}</h3>
      {children && <p className="mt-1 text-[13px] text-fg-muted">{children}</p>}
    </div>
  );
}

const refreshMe = (qc: ReturnType<typeof useQueryClient>) =>
  qc.invalidateQueries({ queryKey: keys.me });

/** A square PNG of the image's centre, 256 pixels a side: what the server keeps as the logo. */
async function squareLogo(file: File): Promise<Blob> {
  const url = URL.createObjectURL(file);
  try {
    const img = new Image();
    img.src = url;
    await img.decode();
    const side = Math.min(img.naturalWidth, img.naturalHeight);
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 256;
    const ctx = canvas.getContext("2d");
    if (!ctx || side === 0) throw new Error("unreadable");
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(
      img,
      (img.naturalWidth - side) / 2,
      (img.naturalHeight - side) / 2,
      side,
      side,
      0,
      0,
      256,
      256,
    );
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob(
        (b) => (b ? resolve(b) : reject(new Error("unreadable"))),
        "image/png",
      ),
    );
  } catch {
    throw new Error(
      "This image cannot be read. Choose a PNG, JPEG or WebP file.",
    );
  } finally {
    URL.revokeObjectURL(url);
  }
}

function LogoCard({ workspace }: { workspace: Workspace }) {
  const qc = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const upload = useMutation({
    mutationFn: async (file: File) =>
      api.setWorkspaceLogo(workspace.id, await squareLogo(file)),
    onSuccess: () => refreshMe(qc),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const remove = useMutation({
    mutationFn: () => api.deleteWorkspaceLogo(workspace.id),
    onSuccess: () => refreshMe(qc),
    onError: (e) => toast.error(errorMessage(e)),
  });
  return (
    <div className={`${card} flex items-center gap-5`}>
      {workspace.logo ? (
        <img
          src={workspace.logo}
          alt=""
          className="size-16 shrink-0 rounded-[14px] object-cover shadow-[0_0_0_1px_var(--border)]"
        />
      ) : (
        <button
          type="button"
          onClick={() => input.current?.click()}
          aria-label="Upload a logo"
          className="flex size-16 shrink-0 items-center justify-center rounded-[14px] text-fg-subtle shadow-[inset_0_0_0_1.5px_var(--border-strong)] transition-colors hover:bg-surface-2 hover:text-fg-muted"
        >
          <ImagePlus className="size-5" />
        </button>
      )}
      <p className="min-w-0 flex-1 text-[13.5px] text-fg-muted">
        {workspace.logo
          ? "Shown next to the name in the bar and the workspace menu."
          : "No logo: the bar shows the name alone."}
      </p>
      <div className="flex shrink-0 gap-2">
        {workspace.logo && (
          <Button
            size="sm"
            variant="ghost"
            loading={remove.isPending}
            onClick={() => remove.mutate()}
          >
            Remove
          </Button>
        )}
        <Button
          size="sm"
          variant="outline"
          loading={upload.isPending}
          onClick={() => input.current?.click()}
        >
          {workspace.logo ? "Replace…" : "Upload…"}
        </Button>
      </div>
      <input
        ref={input}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif,image/avif"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) upload.mutate(f);
        }}
      />
    </div>
  );
}

function NameCard({ workspace }: { workspace: Workspace }) {
  const qc = useQueryClient();
  const [name, setName] = useState(workspace.name);
  const [saved, flashSaved] = useFlash();
  const save = useMutation({
    mutationFn: () => api.renameWorkspace(workspace.id, name.trim()),
    onSuccess: async () => {
      await refreshMe(qc);
      flashSaved();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const dirty = name.trim() !== workspace.name && name.trim() !== "";
  return (
    <form
      className={`${card} flex items-end gap-3`}
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty) save.mutate();
      }}
    >
      <Field
        label="Workspace name"
        htmlFor="ws-name"
        className="min-w-0 flex-1"
      >
        <Input
          id="ws-name"
          maxLength={60}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <DoneButton
        type="submit"
        variant="primary"
        className="h-9"
        disabled={!saved && !dirty}
        loading={save.isPending}
        done={saved}
        doneLabel="Saved"
      >
        Save
      </DoneButton>
    </form>
  );
}

function DeleteCard({ workspace }: { workspace: Workspace }) {
  const { workspaces } = useWorkspace();
  const projects = useProjects();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [confirm, setConfirm] = useState(false);
  const n = (projects.data ?? []).filter(
    (p) => p.workspaceId === workspace.id,
  ).length;
  const last = workspaces.length <= 1;
  const remove = useMutation({
    mutationFn: () => api.deleteWorkspace(workspace.id),
    onSuccess: async () => {
      const next = workspaces.find((w) => w.id !== workspace.id);
      if (next) setCurrentWorkspace(next.id);
      await refreshMe(qc);
      setConfirm(false);
      toast.success(`${workspace.name} deleted`);
      void navigate({ to: "/" });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  // Why it cannot be deleted yet, if it cannot.
  const blocked = last
    ? "It is your only workspace: create another before deleting this one."
    : n > 0
      ? `It has ${n} ${n === 1 ? "project" : "projects"}: move ${n === 1 ? "it" : "them"} to another workspace (project → Settings → General) or delete ${n === 1 ? "it" : "them"} first.`
      : undefined;
  return (
    <div className={`${card} flex items-center gap-5`}>
      <p className="min-w-0 flex-1 text-[13.5px] text-fg-muted">
        {blocked ??
          "It has no projects. Its members lose it from their lists; deleting it cannot be undone."}
      </p>
      <Button
        size="sm"
        variant="danger"
        disabled={!!blocked || !projects.isSuccess}
        onClick={() => setConfirm(true)}
      >
        Delete…
      </Button>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={`Delete ${workspace.name}?`}
        description="It has no projects. Deleting it cannot be undone."
        confirmLabel="Delete"
        danger
        loading={remove.isPending}
        onConfirm={() => remove.mutate()}
      />
    </div>
  );
}
