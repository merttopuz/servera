import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Link2, Mail, UserPlus, X } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/Button";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { CopyField } from "@/components/ui/CopyField";
import { Input, Select } from "@/components/ui/Input";
import { api, errorMessage } from "@/lib/api";
import { cn } from "@/lib/cn";
import { relativeTime } from "@/lib/format";
import { keys, meQuery } from "@/lib/queries";
import type { Invite, Member, Role, Workspace } from "@/lib/types";
import { setCurrentWorkspace, useWorkspace } from "@/lib/workspace";

const ROLES: Array<{ role: Role; label: string; hint: string }> = [
  {
    role: "viewer",
    label: "Viewer",
    hint: "Sees projects, logs and metrics; changes nothing.",
  },
  {
    role: "member",
    label: "Member",
    hint: "Deploys and changes services and variables.",
  },
  {
    role: "admin",
    label: "Admin",
    hint: "Also manages members, settings and deletes projects.",
  },
  {
    role: "owner",
    label: "Owner",
    hint: "Everything, including owners and deleting the workspace.",
  },
];
const roleLabel = (r: Role) => ROLES.find((x) => x.role === r)?.label ?? r;

/**
 * Settings → Workspace → Members: a workspace's members and invitations (ADR 0043). Owners and admins invite by email address and
 * change roles; everyone sees who is in it and can leave it.
 */
export function MembersSection({ workspace }: { workspace: Workspace }) {
  const navigate = useNavigate();
  const me = useQuery(meQuery);
  const myId = me.data?.user.id;
  const canManage = workspace.role === "owner" || workspace.role === "admin";
  const isOwner = workspace.role === "owner";
  const qc = useQueryClient();
  const key = ["workspace", workspace.id, "members"];
  const data = useQuery({
    queryKey: key,
    queryFn: () => api.members(workspace.id),
  });
  const reload = () => qc.invalidateQueries({ queryKey: key });
  const [leaving, setLeaving] = useState(false);
  const { workspaces } = useWorkspace();

  const setRole = useMutation({
    mutationFn: ({ userId, role }: { userId: string; role: Role }) =>
      api.setMemberRole(workspace.id, userId, role),
    onSuccess: () => reload(),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const remove = useMutation({
    mutationFn: (userId: string) => api.removeMember(workspace.id, userId),
    onSuccess: async (_, userId) => {
      if (userId === myId) {
        const next = workspaces.find((w) => w.id !== workspace.id);
        if (next) setCurrentWorkspace(next.id);
        await qc.invalidateQueries({ queryKey: keys.me });
        await qc.invalidateQueries({ queryKey: keys.projects });
        void navigate({ to: "/" });
        toast.success(`You left ${workspace.name}`);
        return;
      }
      await reload();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const revoke = useMutation({
    mutationFn: (id: string) => api.revokeInvite(workspace.id, id),
    onSuccess: () => reload(),
    onError: (e) => toast.error(errorMessage(e)),
  });

  const members = data.data?.members ?? [];
  // The last owner stays: no Leave for them, as the server would refuse it.
  const owners = members.filter((m) => m.role === "owner").length;
  const invites = data.data?.invites ?? [];
  return (
    // One level deeper than other panes, as Account: its sections keep their headings.
    <div>
      <div className="flex flex-col gap-10">
        {canManage && (
          <section>
            <Heading title="Invite People">
              They get a link for their email address; it makes their account or
              adds this workspace to it.
            </Heading>
            <InviteForm
              workspace={workspace}
              isOwner={isOwner}
              onInvited={reload}
            />
          </section>
        )}

        <section>
          <Heading
            title={
              data.isSuccess
                ? `${members.length} ${members.length === 1 ? "Member" : "Members"}`
                : "Members"
            }
          />
          <ul className="flex flex-col divide-y divide-border rounded-[18px] bg-surface-2/60 shadow-[inset_0_0_0_1px_var(--border)]">
            {members.map((m) => (
              <MemberRow
                key={m.userId}
                member={m}
                self={m.userId === myId}
                // Owners manage everyone; admins everyone but owners, and never make one.
                canChange={
                  canManage &&
                  m.userId !== myId &&
                  (isOwner || m.role !== "owner")
                }
                isOwner={isOwner}
                busy={
                  (setRole.isPending &&
                    setRole.variables?.userId === m.userId) ||
                  (remove.isPending && remove.variables === m.userId)
                }
                onRole={(role) => setRole.mutate({ userId: m.userId, role })}
                onRemove={() => remove.mutate(m.userId)}
                onLeave={
                  m.role === "owner" && owners === 1
                    ? undefined
                    : () => setLeaving(true)
                }
              />
            ))}
            {data.isPending && (
              <li className="px-4 py-3 text-[13px] text-fg-muted">Loading…</li>
            )}
          </ul>
        </section>

        {canManage && invites.length > 0 && (
          <section>
            <Heading title="Invitations">
              Waiting to be accepted. Each works for 7 days.
            </Heading>
            <ul className="flex flex-col divide-y divide-border rounded-[18px] bg-surface-2/60 shadow-[inset_0_0_0_1px_var(--border)]">
              {invites.map((i) => (
                <InviteRow
                  key={i.id}
                  invite={i}
                  busy={revoke.isPending && revoke.variables === i.id}
                  onRevoke={() => revoke.mutate(i.id)}
                />
              ))}
            </ul>
          </section>
        )}

        <ConfirmDialog
          open={leaving}
          onOpenChange={setLeaving}
          title={`Leave ${workspace.name}?`}
          description="Its projects disappear from your list. An owner or admin can invite you back."
          confirmLabel="Leave"
          danger
          loading={remove.isPending}
          onConfirm={() => myId && remove.mutate(myId)}
        />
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

function InviteForm({
  workspace,
  isOwner,
  onInvited,
}: {
  workspace: Workspace;
  isOwner: boolean;
  onInvited: () => void;
}) {
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("member");
  const [sent, setSent] = useState<{
    email: string;
    link: string;
    emailed: boolean;
    emailError?: string;
  }>();
  const invite = useMutation({
    mutationFn: () => api.createInvite(workspace.id, email.trim(), role),
    onSuccess: (res) => {
      setSent({
        email: res.invite.email,
        link: `${window.location.origin}/invite/${res.token}`,
        emailed: res.emailed,
        emailError: res.emailError,
      });
      setEmail("");
      onInvited();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const choices = ROLES.filter((r) => isOwner || r.role !== "owner");
  return (
    <div className="flex flex-col gap-3 rounded-[18px] bg-surface-2/60 p-5 shadow-[inset_0_0_0_1px_var(--border)]">
      <form
        className="flex items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (email.trim()) invite.mutate();
        }}
      >
        {/* Fields fill their wrapper (w-full), so the wrappers size them. */}
        <div className="min-w-0 flex-1">
          <Input
            type="email"
            aria-label="Email address to invite"
            placeholder="name@example.com"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </div>
        <div className="w-32 shrink-0">
          <Select
            aria-label="Role"
            value={role}
            onChange={(e) => setRole(e.target.value as Role)}
          >
            {choices.map((r) => (
              <option key={r.role} value={r.role}>
                {r.label}
              </option>
            ))}
          </Select>
        </div>
        <Button
          type="submit"
          variant="primary"
          icon={<UserPlus className="size-4" />}
          loading={invite.isPending}
          disabled={!email.trim()}
        >
          Invite
        </Button>
      </form>
      <p className="text-[12px] text-fg-subtle">
        {ROLES.find((r) => r.role === role)?.hint}
      </p>
      {sent && (
        <div className="mt-1 flex flex-col gap-2 rounded-[12px] bg-surface-3/50 p-4">
          <p className="flex items-center gap-2 text-[13px]">
            {sent.emailed ? (
              <Mail className="size-4 text-success" />
            ) : (
              <Link2 className="size-4 text-fg-muted" />
            )}
            {sent.emailed ? (
              <span>
                Emailed to <span className="font-medium">{sent.email}</span>.
                The link works for 7 days.
              </span>
            ) : (
              <span>
                Send this link to{" "}
                <span className="font-medium">{sent.email}</span>; it works for
                7 days and only for that address.
              </span>
            )}
          </p>
          {sent.emailError && (
            <p className="text-[12px] text-warning">
              The email could not be sent: {sent.emailError}
            </p>
          )}
          <CopyField value={sent.link} label="Copy invitation link" />
        </div>
      )}
    </div>
  );
}

function MemberRow({
  member: m,
  self,
  canChange,
  isOwner,
  busy,
  onRole,
  onRemove,
  onLeave,
}: {
  member: Member;
  self: boolean;
  canChange: boolean;
  isOwner: boolean;
  busy: boolean;
  onRole: (r: Role) => void;
  onRemove: () => void;
  onLeave?: () => void;
}) {
  const choices = ROLES.filter((r) => isOwner || r.role !== "owner");
  return (
    <li
      className={cn("flex items-center gap-3 px-4 py-3", busy && "opacity-60")}
    >
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-2 text-[13.5px] font-medium">
          <span className="truncate">{m.name || m.email}</span>
          {self && (
            <span className="rounded-full bg-surface-3 px-1.5 py-px text-[11px] font-medium text-fg-muted">
              You
            </span>
          )}
        </span>
        {m.name && (
          <span className="block truncate text-[12px] text-fg-muted">
            {m.email}
          </span>
        )}
      </span>
      {canChange ? (
        <div className="w-28 shrink-0">
          <Select
            aria-label={`Role of ${m.name || m.email}`}
            value={m.role}
            disabled={busy}
            onChange={(e) => onRole(e.target.value as Role)}
          >
            {choices.map((r) => (
              <option key={r.role} value={r.role}>
                {r.label}
              </option>
            ))}
          </Select>
        </div>
      ) : (
        <span className="text-[12.5px] text-fg-muted">{roleLabel(m.role)}</span>
      )}
      {self && onLeave ? (
        <Button size="sm" variant="ghost" onClick={onLeave}>
          Leave
        </Button>
      ) : !self && canChange ? (
        <button
          type="button"
          aria-label={`Remove ${m.name || m.email}`}
          onClick={onRemove}
          disabled={busy}
          className="flex size-7 items-center justify-center rounded-[7px] text-fg-subtle transition-colors hover:bg-surface-3 hover:text-danger"
        >
          <X className="size-4" />
        </button>
      ) : (
        <span className="size-7" aria-hidden />
      )}
    </li>
  );
}

function InviteRow({
  invite: i,
  busy,
  onRevoke,
}: {
  invite: Invite;
  busy: boolean;
  onRevoke: () => void;
}) {
  return (
    <li
      className={cn("flex items-center gap-3 px-4 py-3", busy && "opacity-60")}
    >
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13.5px] font-medium">
          {i.email}
        </span>
        <span className="block text-[12px] text-fg-muted">
          {roleLabel(i.role)} · invited {relativeTime(i.createdAt)}
          {i.invitedBy ? ` by ${i.invitedBy}` : ""} · expires{" "}
          {relativeTime(i.expiresAt)}
        </span>
      </span>
      <Button size="sm" variant="ghost" loading={busy} onClick={onRevoke}>
        Revoke
      </Button>
    </li>
  );
}
