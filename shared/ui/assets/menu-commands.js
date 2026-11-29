export function menuAvailability(state) {
  const profiles = state.data?.profiles || [];
  return { ready: Boolean(state.data && !state.busy && !state.sheet && !state.dialog),
    canNew: profiles.length < 100, canExport: profiles.length > 0,
    canApply: state.view === "profiles" && profiles.some(p => p.id === state.selected),
    canDeactivate: Boolean(state.data?.activeId), canFind: state.view === "system" || state.view === "profiles" };
}

export function acceptsCommand(command, flags) {
  if (!flags.ready) return false;
  switch (command) {
    case "new-profile": return flags.canNew;
    case "export": return flags.canExport;
    case "apply": return flags.canApply;
    case "find": return flags.canFind;
    case "deactivate": return flags.canDeactivate;
    case "view:settings": case "refresh": case "import": case "conceal": return true;
    default: return false;
  }
}

export function settingsChord(event) {
  return event.ctrlKey && !event.altKey && !event.shiftKey && !event.metaKey && !event.repeat && !event.isComposing && event.key === ",";
}

// Buttons, selects, IME candidates and multiline editors keep browser semantics.
export function modalKeyAction(event, textInput) {
  if (event.isComposing || event.keyCode === 229) return null;
  if (event.key !== "Enter" && event.key !== "Escape") return null;
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.repeat) return "block";
  if (event.key === "Escape") return "cancel";
  return textInput ? "submit" : null;
}
