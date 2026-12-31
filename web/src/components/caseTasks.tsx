import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { CaseTask } from "../lib/types";
import { formatDate } from "../lib/format";
import { Badge, Button, Card, Empty, Loading, useConfirm, useToast } from "./ui";
import { useUserNames } from "../pages/Cases";

function today() {
  return new Date().toISOString().slice(0, 10);
}

/** Tasks of a case, each optionally assigned to a user and with a due date. */
export function CaseTasks({ caseId, canEdit }: { caseId: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const users = useUserNames();
  const key = ["case-tasks", caseId];
  const tasks = useQuery({ queryKey: key, queryFn: () => api.get<CaseTask[]>(`/cases/${enc(caseId)}/tasks`) });
  const [title, setTitle] = useState("");
  const [assignee, setAssignee] = useState("");
  const [due, setDue] = useState("");

  const refresh = () => qc.invalidateQueries({ queryKey: key });
  const onErr = (e: unknown) => toast(errorMessage(e), true);

  const add = useMutation({
    mutationFn: () => api.post<CaseTask>(`/cases/${enc(caseId)}/tasks`, { title, assignee_id: assignee, due }),
    onSuccess: () => {
      setTitle("");
      setDue("");
      refresh();
    },
    onError: onErr,
  });
  const update = useMutation({
    mutationFn: (v: { id: string; body: Partial<CaseTask> }) => api.put<CaseTask>(`/cases/${enc(caseId)}/tasks/${enc(v.id)}`, v.body),
    onSuccess: refresh,
    onError: onErr,
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/cases/${enc(caseId)}/tasks/${enc(id)}`),
    onSuccess: () => {
      refresh();
      toast("Task deleted");
    },
    onError: onErr,
  });

  const list = tasks.data ?? [];
  const open = list.filter((t) => !t.done).length;
  const hasUsers = (users.data?.length ?? 0) > 0;

  return (
    <Card title={`Tasks${list.length ? ` (${open} open)` : ""}`}>
      <div className="stack">
        {tasks.isLoading && <Loading />}
        {tasks.isError && <div className="muted">{errorMessage(tasks.error)}</div>}
        {tasks.data && list.length === 0 && <Empty title="No tasks yet">Add what needs doing on this case and who does it.</Empty>}
        {list.map((t) => {
          const overdue = !t.done && t.due && t.due < today();
          return (
            <div key={t.id} className="row" style={{ gap: 10, alignItems: "center", opacity: t.done ? 0.6 : 1 }}>
              <input
                type="checkbox"
                checked={t.done}
                disabled={!canEdit || update.isPending}
                onChange={(e) => update.mutate({ id: t.id, body: { done: e.target.checked } })}
                aria-label={`Done: ${t.title}`}
              />
              <span className="grow" style={{ textDecoration: t.done ? "line-through" : "none", wordBreak: "break-word" }}>
                {t.title}
              </span>
              {t.assignee && <Badge>{t.assignee}</Badge>}
              {t.due && <span className={overdue ? "danger-text small" : "muted small"}>{overdue ? "overdue · " : "due "}{formatDate(t.due)}</span>}
              {canEdit && (
                <Button
                  size="sm"
                  variant="ghost"
                  iconOnly
                  title="Delete task"
                  icon={<Trash size={14} />}
                  onClick={async () => {
                    if (await confirm({ title: "Delete this task?", confirm: "Delete", danger: true })) remove.mutate(t.id);
                  }}
                />
              )}
            </div>
          );
        })}
        {canEdit && (
          <form
            className="row"
            style={{ gap: 8, flexWrap: "wrap", marginTop: 4 }}
            onSubmit={(e) => {
              e.preventDefault();
              if (title.trim()) add.mutate();
            }}
          >
            <input className="input" style={{ flex: "1 1 220px" }} placeholder="New task" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={300} />
            {hasUsers && (
              <select className="select" style={{ width: 150 }} value={assignee} onChange={(e) => setAssignee(e.target.value)} aria-label="Assign to">
                <option value="">Nobody</option>
                {users.data!.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.username}
                  </option>
                ))}
              </select>
            )}
            <input className="input" type="date" style={{ width: 160 }} value={due} onChange={(e) => setDue(e.target.value)} aria-label="Due date" />
            <Button type="submit" disabled={!title.trim()} loading={add.isPending}>
              Add task
            </Button>
          </form>
        )}
      </div>
    </Card>
  );
}
