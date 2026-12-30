// Package imports extracts the imports of source files and resolves them to
// repository paths, for the gate's boundaries check (SPEC.md, "arc gate").
// Go resolves through `go list -json`; Python and TS/JS parse import lines.
package imports

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Import is one import in a source file.
type Import struct {
	Path string // repo-relative file or package dir it resolves to, slash-separated; "" if external
	Raw  string // the import as written
	Line int    // 1-based line of the import (of its specifier, for multi-line statements)
	// Lines lists every line that uses the import, when the import was
	// narrowed to Path by the names the file references (a C# namespace
	// declared in several directories); Line is then the first of them.
	// Nil for imports charged at their declaration.
	Lines []int
}

// ReadFunc returns the content of a repo-relative file; ok is false when it
// is not a regular file or no longer exists.
type ReadFunc func(path string) (data []byte, ok bool, err error)

// Imports reads files (repo-relative, slash-separated) from the working tree
// and returns the imports of each one in a supported language. Files in other
// languages, or that do not exist, are absent from the result.
func Imports(root string, files []string) (map[string][]Import, error) {
	return ImportsWith(root, files, WorkingTree(root))
}

// WorkingTree returns a ReadFunc for the regular files on disk under root.
func WorkingTree(root string) ReadFunc {
	return func(p string) ([]byte, bool, error) {
		fp := filepath.Join(root, filepath.FromSlash(p))
		fi, err := os.Lstat(fp)
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		if err != nil || !fi.Mode().IsRegular() {
			return nil, false, err
		}
		data, err := os.ReadFile(fp)
		return data, err == nil, err
	}
}

// ImportsWith is Imports with file contents taken from read (the gate uses
// it to judge staged content). Resolution still looks at the working tree.
func ImportsWith(root string, files []string, read ReadFunc) (map[string][]Import, error) {
	out := map[string][]Import{}
	var (
		goFiles   []string
		csIndex   *csharpIndex
		gdClasses map[string]string
		gdRoot    string
		gdIndexed bool
		jsIdx     *jsIndex
		pyIdx     *pyIndex
	)
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f))
		var parse func(root, file string, data []byte) []Import
		switch ext {
		case ".go":
			goFiles = append(goFiles, f)
			continue
		case ".py":
			if pyIdx == nil {
				pyIdx = newPyIndex(root)
			}
			parse = func(r, file string, data []byte) []Import {
				return pythonImports(r, file, data, pyIdx)
			}
		case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
			if jsIdx == nil {
				jsIdx = newJSIndex(root)
			}
			parse = func(r, file string, data []byte) []Import {
				return jsImports(r, file, data, jsIdx)
			}
		case ".cs":
			if csIndex == nil {
				csIndex = buildCSharpNamespaceIndex(root)
			}
			parse = func(r, file string, data []byte) []Import {
				return csharpImports(r, file, data, csIndex)
			}
		case ".gd":
			if !gdIndexed {
				gdClasses, gdRoot = buildGDIndex(root)
				gdIndexed = true
			}
			parse = func(r, file string, data []byte) []Import {
				return gdscriptImports(r, file, data, gdClasses, gdRoot)
			}
		default:
			if spec := loadDeclarativeLanguages()[ext]; spec != nil {
				s := spec
				parse = func(r, file string, data []byte) []Import {
					return declarativeImports(r, file, data, s)
				}
			} else {
				continue
			}
		}
		data, ok, err := read(f)
		if err != nil {
			return nil, err
		}
		if ok {
			out[f] = parse(root, f, data)
		}
	}
	if len(goFiles) > 0 {
		if err := goImports(root, goFiles, read, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// isFile and isDir report whether a repo-relative path exists on disk as a
// regular file or a directory.
func isFile(root, rel string) bool {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && fi.Mode().IsRegular()
}

func isDir(root, rel string) bool {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && fi.IsDir()
}

// inRepo cleans a path joined from repo-relative parts; ok is false when it
// escapes the repository.
func inRepo(p string) (string, bool) {
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) {
		return "", false
	}
	return p, true
}

// lineAt returns the 1-based line of byte offset off in src.
func lineAt(src string, off int) int {
	return strings.Count(src[:off], "\n") + 1
}

// Parses reports whether arc can read imports from file, judged by its
// extension. Images, data and docs cannot import anything, so the graph
// analyzers use this to tell code from other files.
func Parses(file string) bool {
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts", ".cs", ".gd":
		return true
	default:
		return loadDeclarativeLanguages()[ext] != nil
	}
}
