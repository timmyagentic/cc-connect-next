import type { ProjectDetail, ProjectSettingsUpdate } from '../../api/projects';

export type ProjectDraft = { workDir: string; replyFooter: boolean; injectSender: boolean };

// Scope is intentionally narrow: permissions require the binding-aware review,
// and changing a project's footer must not change the global language.
export function projectPatch(project: ProjectDetail | null, draft: ProjectDraft): ProjectSettingsUpdate | null {
  if (!project?.revision || !project.name) return null;
  const updates: ProjectSettingsUpdate = {};
  if (draft.workDir.trim() !== (project.work_dir || '').trim()) updates.work_dir = draft.workDir.trim();
  if (draft.replyFooter !== (project.reply_footer !== false)) updates.reply_footer = draft.replyFooter;
  if (draft.injectSender !== (project.inject_sender === true)) updates.inject_sender = draft.injectSender;
  return Object.keys(updates).length ? { ...updates, revision: project.revision } : null;
}
