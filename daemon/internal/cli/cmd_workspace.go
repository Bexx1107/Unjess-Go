package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

func handleWorkspace(sess *CommandSession, args string) {
	target := strings.TrimSpace(args)
	if target == "" {
		PrintInfo(fmt.Sprintf("Active workspace: %s", sess.Workspace))
		if sess.HM != nil {
			workspaces := sess.HM.ListWorkspaces()
			if len(workspaces) > 0 {
				fmt.Println()
				fmt.Printf("%s%sRecent Workspaces (%d):%s\n", ColorBold, ColorAccent, len(workspaces), ColorReset)
				for _, w := range workspaces {
					wPath := fmt.Sprint(w["path"])
					wName := fmt.Sprint(w["name"])
					marker := "  "
					if wPath == sess.Workspace {
						marker = "* "
					}
					fmt.Printf("%s%-35s (%s)\n", marker, wPath, wName)
				}
				fmt.Println()
			}
		}
		PrintInfo("Switch workspace: /workspace <path>")
		return
	}

	cleanPath := filepath.Clean(target)
	if sess.HM != nil {
		res, err := sess.HM.SelectWorkspace(cleanPath)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to select workspace '%s': %v", cleanPath, err))
			return
		}
		if actual, ok := res["workspace"].(string); ok && actual != "" {
			sess.Workspace = actual
		} else {
			sess.Workspace = cleanPath
		}
	} else {
		sess.Workspace = cleanPath
	}
	PrintSuccess(fmt.Sprintf("Workspace switched to: %s", sess.Workspace))
}

func handleFiles(sess *CommandSession, args string) {
	filter := strings.ToLower(strings.TrimSpace(args))
	files := workspace.ListWorkspaceFiles(sess.Workspace, 200)

	fmt.Println()
	fmt.Printf("%s%sWorkspace Files (%s):%s\n", ColorBold, ColorAccent, sess.Workspace, ColorReset)
	count := 0
	for _, f := range files {
		if filter != "" && !strings.Contains(strings.ToLower(f.Path), filter) && !strings.Contains(strings.ToLower(f.Name), filter) {
			continue
		}
		count++
		if f.IsDir {
			fmt.Printf("  %s%s%s/%s\n", ColorBold, ColorCyanBright, f.Path, ColorReset)
		} else {
			fmt.Printf("  %-45s %s(%d bytes)%s\n", f.Path, ColorDim, f.Size, ColorReset)
		}
	}
	if count == 0 {
		PrintInfo("No files matching filter found.")
	} else {
		fmt.Printf("\n%sTotal: %d file(s)%s\n", ColorDim, count, ColorReset)
	}
	fmt.Println()
}

func handleGit(sess *CommandSession) {
	gitInfo := workspace.GetGitInfo(sess.Workspace)
	fmt.Println()
	fmt.Printf("%s%sGit Status (%s):%s\n", ColorBold, ColorAccent, sess.Workspace, ColorReset)
	branch := gitInfo.Branch
	if branch == "" {
		branch = "(none / detached)"
	}
	fmt.Printf("  Branch:        %s%s%s\n", ColorCyanBright, branch, ColorReset)
	fmt.Printf("  Dirty:         %t\n", gitInfo.IsDirty)
	fmt.Printf("  Changed Files: %d\n", gitInfo.ChangedCount)

	cmd := exec.Command("git", "status", "-s")
	cmd.Dir = sess.Workspace
	if out, err := cmd.Output(); err == nil && len(out) > 0 {
		fmt.Printf("\n%sPorcelain Status:%s\n%s", ColorDim, ColorReset, string(out))
	}
	fmt.Println()
}

func handleAttach(sess *CommandSession, isImage bool, args string) {
	filePath := strings.TrimSpace(args)
	if filePath == "" {
		if isImage {
			PrintWarn("Usage: /image <filepath>")
		} else {
			PrintWarn("Usage: /attach <filepath>")
		}
		return
	}

	if !filepath.IsAbs(filePath) && sess.Workspace != "" {
		filePath = filepath.Join(sess.Workspace, filePath)
	}

	if _, err := os.Stat(filePath); err != nil {
		PrintError(fmt.Sprintf("File not found: %s", filePath))
		return
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	isImg := isImage || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".bmp"

	if isImg {
		img, err := LoadImageAttachment(filePath)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to load image '%s': %v", filePath, err))
			return
		}
		sess.PendingImages = append(sess.PendingImages, img)
		PrintSuccess(fmt.Sprintf("Image attached: %s (Total pending images: %d)", filepath.Base(filePath), len(sess.PendingImages)))
	} else {
		att, err := LoadFileAttachment(filePath)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to load file attachment '%s': %v", filePath, err))
			return
		}
		sess.PendingAttachments = append(sess.PendingAttachments, att)
		PrintSuccess(fmt.Sprintf("File attached: %s (Total pending attachments: %d)", filepath.Base(filePath), len(sess.PendingAttachments)))
	}
}

func handleExec(ctx context.Context, sess *CommandSession, cmd string) {
	cmdStr := strings.TrimSpace(cmd)
	if cmdStr == "" {
		PrintWarn("Usage: /exec <shell command>")
		return
	}

	fmt.Printf("%s$ %s%s\n", ColorDim, cmdStr, ColorReset)
	te := tools.NewToolExecutor(sess.Workspace, 120)
	if sess.Settings != nil && sess.Settings.StrictWorkspaceSandbox {
		te.StrictWorkspaceSandbox = true
	}
	out, success := te.Execute(ctx, "run_command", map[string]any{"command": cmdStr})
	if success {
		fmt.Println(out)
	} else {
		PrintError(out)
	}
}
