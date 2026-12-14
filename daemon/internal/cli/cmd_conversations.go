package cli

import (
	"fmt"
	"strconv"
	"strings"
	"unjess-daemon/internal/worktree"
)

func handleNewConv(sess *CommandSession, args string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	title := strings.TrimSpace(args)
	if title == "" {
		title = "New Conversation"
	}

	res := sess.HM.CreateConversation(title, sess.Workspace, sess.AgentMode)
	if res != nil {
		if id, ok := res["id"].(string); ok && id != "" {
			sess.ConvID = id
		}
	}
	PrintSuccess(fmt.Sprintf("Created new conversation: %s (%s)", title, sess.ConvID))
}

func handleConversations(sess *CommandSession) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	state := sess.HM.GetFullStatePayload()
	convsRaw, _ := state["conversations"].([]any)
	if len(convsRaw) == 0 {
		PrintInfo("No conversations found.")
		return
	}

	fmt.Println()
	fmt.Printf("%s%sConversations (%d):%s\n", ColorBold, ColorAccent, len(convsRaw), ColorReset)
	for _, c := range convsRaw {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		id := fmt.Sprint(cm["id"])
		title := fmt.Sprint(cm["title"])
		if title == "" || title == "<nil>" {
			title = "Untitled"
		}
		turnsCount := 0
		if turns, ok := cm["turns"].([]any); ok {
			turnsCount = len(turns)
		}

		activeMarker := "  "
		idColor := ColorCyanBright
		if id == sess.ConvID {
			activeMarker = "* "
			idColor = ColorGreenBright
		}

		activeBadge := ""
		if id == sess.ConvID {
			activeBadge = fmt.Sprintf(" %s%s[ACTIVE]%s", ColorBold, ColorGreenBright, ColorReset)
		}

		fmt.Printf("%s%s[%s]%s %s (%d turns)%s\n",
			activeMarker, idColor, id, ColorReset, title, turnsCount, activeBadge)
	}
	fmt.Println()
	PrintInfo("Switch conversation: /switch <conv_id>, New: /new [title]")
}

func handleSwitchConv(sess *CommandSession, args string) {
	targetID := strings.TrimSpace(args)
	if targetID == "" {
		PrintWarn("Usage: /switch <conv_id>")
		return
	}

	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}

	state := sess.HM.GetFullStatePayload()
	convsRaw, _ := state["conversations"].([]any)
	var foundID string
	var foundTitle string
	var foundWS string
	for _, c := range convsRaw {
		if cm, ok := c.(map[string]any); ok {
			id := fmt.Sprint(cm["id"])
			if id == targetID || strings.HasPrefix(id, targetID) {
				foundID = id
				foundTitle = fmt.Sprint(cm["title"])
				foundWS = fmt.Sprint(cm["workspace"])
				break
			}
		}
	}

	if foundID == "" {
		PrintError(fmt.Sprintf("No conversation matching '%s' found.", targetID))
		return
	}

	sess.ConvID = foundID
	if foundWS != "" && foundWS != "<nil>" {
		sess.Workspace = foundWS
		_, _ = sess.HM.SelectWorkspace(foundWS)
	}
	PrintSuccess(fmt.Sprintf("Switched to conversation: %s (%s)", foundTitle, foundID))
}

func handleClearConv(sess *CommandSession) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	sess.HM.ClearConversation(sess.ConvID)
	PrintSuccess(fmt.Sprintf("Conversation '%s' turns cleared.", sess.ConvID))
}

func handleDeleteConv(sess *CommandSession, args string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	targetID := strings.TrimSpace(args)
	if targetID == "" {
		targetID = sess.ConvID
	} else {
		state := sess.HM.GetFullStatePayload()
		if convs, ok := state["conversations"].([]any); ok {
			for _, c := range convs {
				if cm, ok := c.(map[string]any); ok {
					id := fmt.Sprint(cm["id"])
					if id == targetID || strings.HasPrefix(id, targetID) {
						targetID = id
						break
					}
				}
			}
		}
	}

	sess.HM.DeleteConversation(targetID)
	PrintSuccess(fmt.Sprintf("Conversation '%s' deleted.", targetID))

	if targetID == sess.ConvID {
		sess.ConvID = sess.HM.ActiveConversationID()
		if sess.ConvID == "" {
			newConv := sess.HM.CreateConversation("New Conversation", sess.Workspace, sess.AgentMode)
			if newConv != nil {
				if id, ok := newConv["id"].(string); ok && id != "" {
					sess.ConvID = id
				}
			}
		}
		PrintInfo(fmt.Sprintf("Active conversation is now: %s", sess.ConvID))
	}
}

func handleCompact(sess *CommandSession) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	PrintInfo("Compacting conversation context...")
	res, err := sess.HM.CompactConversation(sess.ConvID)
	if err != nil {
		PrintError(fmt.Sprintf("Context compaction failed: %v", err))
		return
	}
	msg := "Conversation context compacted successfully."
	if summary, ok := res["summary"].(string); ok && summary != "" {
		msg = fmt.Sprintf("Conversation context compacted. Summary:\n%s", summary)
	}
	PrintSuccess(msg)
}

func handleUndo(sess *CommandSession, args string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}

	turnIdx := -1
	if strings.TrimSpace(args) != "" {
		if idx, err := strconv.Atoi(strings.TrimSpace(args)); err == nil {
			turnIdx = idx
		} else {
			PrintWarn("Usage: /undo [turn_index]")
			return
		}
	} else {
		state := sess.HM.GetFullStatePayload()
		if convs, ok := state["conversations"].([]any); ok {
			for _, c := range convs {
				if cm, ok := c.(map[string]any); ok && fmt.Sprint(cm["id"]) == sess.ConvID {
					if turns, ok := cm["turns"].([]any); ok {
						if len(turns) > 0 {
							turnIdx = len(turns) - 1
						}
					}
					break
				}
			}
		}
		if turnIdx == -1 {
			PrintWarn("Conversation has no turns to undo.")
			return
		}
	}

	res, err := sess.HM.UndoToTurn(sess.ConvID, "", turnIdx)
	if err != nil {
		PrintError(fmt.Sprintf("Undo failed: %v", err))
		return
	}

	turnsRemoved := res["turns_removed"]
	PrintSuccess(fmt.Sprintf("Undo completed. Turns removed: %v", turnsRemoved))

	if restored, ok := res["restored_files"].([]string); ok && len(restored) > 0 {
		fmt.Printf("%sRestored files:%s\n", ColorGreen, ColorReset)
		for _, f := range restored {
			fmt.Printf("  + %s\n", f)
		}
	}
	if deleted, ok := res["deleted_files"].([]string); ok && len(deleted) > 0 {
		fmt.Printf("%sDeleted undo artifacts:%s\n", ColorRed, ColorReset)
		for _, f := range deleted {
			fmt.Printf("  - %s\n", f)
		}
	}
}

func handleRevert(sess *CommandSession, args string) {
	parts := strings.Fields(args)
	if len(parts) == 0 {
		PrintWarn("Usage: /revert <file_path> [hunk_index]")
		return
	}
	filePath := parts[0]
	hunkIdx := 0
	if len(parts) > 1 {
		if idx, err := strconv.Atoi(parts[1]); err == nil {
			hunkIdx = idx
		} else {
			PrintWarn("Invalid hunk index. Usage: /revert <file_path> [hunk_index]")
			return
		}
	}

	out, err := worktree.RevertHunkInFile(sess.Workspace, filePath, hunkIdx, "")
	if err != nil {
		PrintError(fmt.Sprintf("Revert failed: %v", err))
	} else {
		PrintSuccess(fmt.Sprintf("Reverted hunk %d in %s:\n%s", hunkIdx, filePath, out))
	}
}
