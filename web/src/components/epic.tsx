import { Gamepad2 } from "lucide-react";
import { errorMessage } from "../lib/api";
import { copyText, useToast } from "./ui";

/**
 * Link to epic-lookup.com for a username. The site asks for a captcha and has
 * no address for a search, so the username is copied for pasting there.
 * Nothing is shown for email addresses.
 */
export function EpicLookupLink({ username, compact }: { username: string; compact?: boolean }) {
  const toast = useToast();
  const name = username.trim().replace(/^@/, "");
  if (!name || name.includes("@")) return null;
  return (
    <a
      className={compact ? "btn ghost sm icon" : "btn"}
      href="https://epic-lookup.com/"
      target="_blank"
      rel="noopener noreferrer"
      title="Open Epic lookup (Epic Games, Fortnite) and copy the username"
      aria-label="Open Epic lookup"
      onClick={() =>
        copyText(name).then(
          () => toast(`Copied ${name}. Choose "Epic Display Name" on the site and paste it.`),
          (e) => toast(errorMessage(e), true),
        )
      }
    >
      <Gamepad2 />
      {!compact && "Open Epic lookup"}
    </a>
  );
}
