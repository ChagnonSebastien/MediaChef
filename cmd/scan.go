package cmd

import (
	"fmt"
	"github.com/spf13/cobra"
)

var paths []string

var scanCmd = &cobra.Command{
	Use:   "scan",
	Short: "Scan specified paths",
	Long:  `Scan command that accepts multiple path flags and prints hello world with all provided paths.`,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("hello world")
		fmt.Println("Paths provided:")
		for _, path := range paths {
			fmt.Printf("  - %s\n", path)
		}
	},
}

func init() {
	rootCmd.AddCommand(scanCmd)
	scanCmd.Flags().StringArrayVarP(&paths, "path", "p", []string{}, "Path to scan (can be specified multiple times)")
}
