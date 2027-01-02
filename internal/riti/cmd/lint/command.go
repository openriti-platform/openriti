// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint

// The riti lint command tree, built with cobra.
//
import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/openriti-platform/openriti/internal/riti/auth"
	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
)

// exitErrorf returns the exit error for a deliberate non-zero status, or nil
// for zero. It is the one place a status is chosen, so ErrFindings and ErrUsage
// are not spread across the call sites.
func exitErrorf(code int) error {
	if code == 0 {
		return nil
	}
	return &ExitError{Code: code}
}

// legacyError prints a diagnostic followed by the usage block, and returns the
// usage-error exit code. This is the reporting shape every error path in the
// pre-cobra CLI used.
func legacyError(msg string) error {
	fmt.Fprint(os.Stderr, msg+"\n\n")
	fmt.Print(usageText)
	return exitErrorf(2)
}

// renamedCmd builds a hidden command that only reports a rename.
func renamedCmd(name, message string) *cobra.Command {
	return &cobra.Command{
		Use:    name,
		Hidden: true,
		RunE: func(*cobra.Command, []string) error {
			return legacyError("Error: " + message)
		},
	}
}

func newHelpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help",
		Short: "Show help for the linter",
		RunE: func(*cobra.Command, []string) error {
			fmt.Print(usageText)
			return nil
		},
	}
}

// NewLintCmd builds the linter command and its help subcommand.
func NewLintCmd() *cobra.Command {
	requireLogin := auth.RequireLogin()
	var output outputFormat
	cmd := &cobra.Command{
		Use:           "lint [file|folder]",
		Short:         "Validate OpenRiti resources",
		SilenceUsage:  true,
		SilenceErrors: true,
		Annotations:   map[string]string{config.SkipContextBootstrapAnnotation: ""},
		// Only the first positional argument is used; the rest have always
		// been ignored rather than rejected.
		Args: cobra.ArbitraryArgs,
		RunE: recovered("riti lint", func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				if guidance := retiredLintCommandGuidance(args[0]); guidance != "" {
					return legacyError(fmt.Sprintf("Error: the %q subcommand has been removed. %s", args[0], guidance))
				}
			}
			render := mustBool(cmd, "render")
			if cmd.Flags().Changed("render") && !render {
				return legacyError("Error: --render=false has been replaced by --run-render-validation=skip (or -rv=skip).")
			}
			skipRender := cmd.Flags().Changed("run-render-validation")
			if skipRender {
				mode := mustString(cmd, "run-render-validation")
				if mode != "skip" {
					return legacyError(fmt.Sprintf("Error: unsupported render validation mode %q. Use --run-render-validation=skip.", mode))
				}
				if render {
					return legacyError("Error: --render and --run-render-validation=skip cannot be used together.")
				}
			}
			if err := requireLogin(cmd, args); err != nil {
				return err
			}
			// Test-only recovery hook: when OCC_TEST_PANIC is set the command
			// panics so the black-box recovery test can exercise the recovered
			// decorator end-to-end (exit code 1 + internal-error report on
			// stderr). It is never set in normal use.
			if env := os.Getenv("OCC_TEST_PANIC"); env != "" {
				panic(env)
			}

			f := validateFlags{
				batch:           mustBool(cmd, "batch"),
				recursive:       mustBool(cmd, "recursive"),
				output:          output.selected(),
				parallel:        mustInt(cmd, "parallel"),
				quiet:           mustBool(cmd, "quiet"),
				verbose:         mustBool(cmd, "verbose"),
				templateVersion: mustString(cmd, "template-version"),
				fix:             mustBool(cmd, "fix"),
				render:          render,
				skipRender:      skipRender,
			}
			path := "."
			if len(args) > 0 {
				path = args[0]
			} else if count := cmd.Flags().NFlag(); count > 0 && !(count == 1 && f.quiet) {
				return legacyError("Error: missing file or folder path")
			}
			if !cmd.Flags().Changed("batch") && !cmd.Flags().Changed("recursive") {
				f.recursive = true
			}
			return runValidate(f, path, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}),
	}

	fs := cmd.Flags()
	fs.BoolP("batch", "b", false, "batch mode: validate all YAML files under the given folder")
	fs.BoolP("recursive", "r", false, "scan every subfolder for YAML files and validate them")
	fs.VarP(&output, "output", "o", "output format: json, yaml, or text")
	fs.IntP("parallel", "p", runtime.GOMAXPROCS(0), "number of parallel workers for folder validation (default: number of CPUs)")
	fs.BoolP("quiet", "q", false, "print only errors; no output if there are none")
	fs.BoolP("verbose", "v", false, "include full diagnostic locations and codes, plus debug detail")
	fs.Bool("no-color", false, "accepted for compatibility; text output uses plain severity labels")
	fs.String("template-version", "", "template version to validate against (e.g. v1.2.0, v1.3.0, latest); also saved as the current version")
	fs.Bool("fix", false, "repair misspelled field, kind and enum values and normalize YAML formatting")
	fs.Bool("render", false, "enable post-render validation for a file")
	fs.String("run-render-validation", "", "use skip to omit post-render validation")

	// Keep pflag's diagnostics in the shape the previous flag-based CLI used.
	// The message and the usage block are printed here, in that order, because
	// the standalone binary used to print them from its top-level dispatcher and
	// as a subtree there is no such dispatcher left to intercept the error.
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		var unknown *pflag.NotExistError
		msg := stdlibFlagMessage(err)
		if errors.As(err, &unknown) && unknown.GetSpecifiedName() == "obj" {
			msg = "The -obj and --obj flags have been removed. Use -ojson or --output json."
		}
		fmt.Fprintln(c.ErrOrStderr(), msg)
		fmt.Fprint(c.ErrOrStderr(), c.UsageString())
		return ErrUsage
	})

	cmd.SetHelpFunc(func(c *cobra.Command, _ []string) {
		fmt.Fprint(c.OutOrStdout(), usageText)
	})
	help := newHelpCmd()
	cmd.AddCommand(
		help,
		newTemplateCmd(),
		renamedCmd("config", "'riti lint config' is not a command"),
	)
	cmd.SetHelpCommand(help)
	return cmd
}

type outputFormat string

const (
	outputText outputFormat = "text"
	outputJSON outputFormat = "json"
	outputYAML outputFormat = "yaml"
)

func (f *outputFormat) selected() outputFormat {
	if *f == "" {
		return outputText
	}
	return *f
}

func (f *outputFormat) String() string { return string(f.selected()) }
func (*outputFormat) Type() string     { return "format" }

func (f *outputFormat) Set(value string) error {
	if *f != "" {
		return fmt.Errorf("specify the output format only once")
	}
	switch format := outputFormat(value); format {
	case outputText, outputJSON, outputYAML:
		*f = format
		return nil
	default:
		return fmt.Errorf("unsupported output format %q; choose json, yaml, or text", value)
	}
}

var (
	pflagUnknownShorthand = regexp.MustCompile(`^unknown shorthand flag: '.' in (-.+)$`)
	pflagUnknownFlag      = regexp.MustCompile(`^unknown flag: (--.+)$`)
	pflagNeedsArgShort    = regexp.MustCompile(`^flag needs an argument: '.' in (-.+)$`)
	pflagNeedsArgLong     = regexp.MustCompile(`^flag needs an argument: (--.+)$`)
	pflagInvalidValue     = regexp.MustCompile(`^invalid argument "([^"]*)" for "-([a-zA-Z0-9-]+)(?:,[^"]*)?" flag:`)
)

// stdlibFlagMessage rewrites pflag's wording to the wording the flag package
// produced, because that text is part of the CLI's observable surface. Note
// that the flag package spells every flag with a single leading dash, even when
// the user typed two.
func stdlibFlagMessage(err error) string {
	msg := err.Error()
	switch {
	case pflagUnknownShorthand.MatchString(msg):
		return "flag provided but not defined: " + pflagUnknownShorthand.FindStringSubmatch(msg)[1]
	case pflagUnknownFlag.MatchString(msg):
		return "flag provided but not defined: -" + strings.TrimPrefix(pflagUnknownFlag.FindStringSubmatch(msg)[1], "--")
	case pflagNeedsArgShort.MatchString(msg):
		return "flag needs an argument: " + pflagNeedsArgShort.FindStringSubmatch(msg)[1]
	case pflagNeedsArgLong.MatchString(msg):
		return "flag needs an argument: -" + strings.TrimPrefix(pflagNeedsArgLong.FindStringSubmatch(msg)[1], "--")
	case pflagInvalidValue.MatchString(msg):
		var invalid *pflag.InvalidValueError
		if errors.As(err, &invalid) && invalid.GetFlag().Name == "output" {
			return msg
		}
		m := pflagInvalidValue.FindStringSubmatch(msg)
		return fmt.Sprintf("invalid value %q for flag -%s: parse error", m[1], m[2])
	}
	return msg
}

func mustBool(cmd *cobra.Command, name string) bool {
	v, _ := cmd.Flags().GetBool(name)
	return v
}

func mustInt(cmd *cobra.Command, name string) int {
	v, _ := cmd.Flags().GetInt(name)
	return v
}

func mustString(cmd *cobra.Command, name string) string {
	v, _ := cmd.Flags().GetString(name)
	return v
}

// singleDashLongFlags lists long options accepted with one leading dash.
// pflag would otherwise parse them as a cluster of shorthand options.
var singleDashLongFlags = map[string]bool{
	"recursive":        true,
	"obj":              true, // Normalize the retired flag for the migration error.
	"fix":              true,
	"no-color":         true,
	"template-version": true,
	"render":           true,
}

func retiredLintCommandGuidance(arg string) string {
	switch arg {
	case "vali", "validate":
		return "Use 'riti lint <path>' or 'riti lint' to validate resources."
	case "schema", "templates":
		return "Use 'riti lint --template-version <version> <path>' to select a template for validation."
	case "version":
		return "Use 'riti version' to display the installed version."
	default:
		return ""
	}
}

// NormalizeArgs accepts alternate flag spellings for riti lint.
// Arguments after -- are literal paths, and other commands use Cobra's parsing.
func NormalizeArgs(args []string) []string {
	if len(args) < 2 || args[0] != "lint" {
		return args
	}
	// Dispatch retired syntax to the migration error even with trailing help
	// or flags that Cobra would otherwise handle before the command runs.
	if retiredLintCommandGuidance(args[1]) != "" {
		return args[:2]
	}
	out := append([]string(nil), args...)
	for i, arg := range out[1:] {
		if arg == "--" {
			break
		}
		switch arg {
		case "--h":
			out[i+1] = "--help"
		case "--otext":
			out[i+1] = "--output=text"
		default:
			if spelling := longOnlySpelling(arg); spelling != "" {
				out[i+1] = "--" + spelling
			}
		}
	}
	return out
}

// longOnlySpelling returns the long-flag spelling of a single-dash argument, or
// "" when the argument is not a long-only flag.
func longOnlySpelling(arg string) string {
	if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") {
		return ""
	}
	body := arg[1:]
	name, _, _ := strings.Cut(body, "=")
	if name == "rv" {
		return "run-render-validation" + strings.TrimPrefix(body, name)
	}
	if singleDashLongFlags[name] {
		return body
	}
	return ""
}
