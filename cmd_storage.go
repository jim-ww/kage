package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/spf13/cobra"
)

// newStorageCmd groups controls over local storage encryption.
// cfgPath/debug/debugXML are the root command's persistent flag values.
func newStorageCmd(cfgPath *string, debug *bool, debugXML *bool) *cobra.Command {
	storageCmd := &cobra.Command{
		Use:   "storage",
		Short: "Manage local storage encryption",
	}
	storageCmd.AddCommand(&cobra.Command{
		Use:   "rotate-key",
		Short: "Encrypt stored messages under a new key",
		Long: "Make a new key for local storage encryption. New messages are encrypted with it from now on, " +
			"and the stored ones are re-encrypted with it by kage's background service, which carries on if this command is interrupted. " +
			"The old key is dropped once nothing is encrypted with it. The storage password stays the same.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRotateStorageKey(cmd.OutOrStdout(), *cfgPath, *debug, *debugXML)
		},
	})
	return storageCmd
}

// storageProgressEvery is how often rotate-key asks how far resealing is.
var storageProgressEvery = 200 * time.Millisecond

// runRotateStorageKey has the daemon rotate the storage key and reports how
// far resealing under it is, until it's done.
func runRotateStorageKey(out io.Writer, cfgPath string, debug, debugXML bool) error {
	if err := daemon.EnsureRunning(cfgPath, debug, debugXML); err != nil {
		return fmt.Errorf("starting kage's background service: %w", err)
	}
	sockPath, err := config.File("kage.sock")
	if err != nil {
		return err
	}
	conn, err := ipc.Dial(sockPath, nil)
	if err != nil {
		return fmt.Errorf("connecting to kage's background service: %w", err)
	}
	defer conn.Close()
	if notice, err := checkDaemonVersion(conn); err != nil {
		return err
	} else if notice != "" {
		return fmt.Errorf("%s", notice)
	}

	rot, err := do(conn, rotateStorageKeyReq{})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "new messages are encrypted under storage key %d\n", rot.Gen)
	return reportResealing(out, rot, func() (storageJobStatus, error) {
		return do(conn, storageJobStatusReq{})
	})
}

// reportResealing writes how many of rot.Total rows are resealed, polling
// status, until the storage job is done; on a terminal, one line rewritten
// in place.
func reportResealing(out io.Writer, rot storageRotation, status func() (storageJobStatus, error)) error {
	live := isTerminal(out)
	var shown int64 = -1
	for {
		st, err := status()
		if err != nil {
			return err
		}
		done := min(max(st.Resealed-rot.ResealedBefore, 0), rot.Total)
		if !st.Running {
			done = rot.Total - min(st.Left, rot.Total)
		}
		if live && done != shown {
			fmt.Fprintf(out, "\rre-encrypting stored messages: %d of %d", done, rot.Total)
			shown = done
		}
		if !st.Running {
			if live {
				fmt.Fprintln(out)
			}
			if st.Err != "" {
				return fmt.Errorf("re-encrypting stopped, and carries on at the next start of kage's background service: %s", st.Err)
			}
			if st.Left > 0 {
				return fmt.Errorf("%d stored items don't decrypt and stay under their old key, which is kept for them", st.Left)
			}
			fmt.Fprintf(out, "re-encrypted %d stored messages, drafts, queued sends and OMEMO keys under the new key\n", rot.Total)
			return nil
		}
		time.Sleep(storageProgressEvery)
	}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
