/*
Copyright The ORAS Authors.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package root

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras/cmd/oras/internal/display/metadata/model"
)

// layoutInvalidLine returns the "Invalid: oci-layout: ..." line from a check
// output, so the whole-layout and tag-check messages can be compared.
func layoutInvalidLine(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Invalid: oci-layout:") {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("output has no 'Invalid: oci-layout:' line:\n%s", out)
	return ""
}

func Test_check_tagValidatesLayoutFile(t *testing.T) {
	variants := []struct {
		name  string
		write func(t *testing.T, layoutDir string)
	}{
		{
			name: "missing",
			write: func(t *testing.T, layoutDir string) {
				t.Helper()
				if err := os.Remove(filepath.Join(layoutDir, ocispec.ImageLayoutFile)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "empty",
			write: func(t *testing.T, layoutDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(layoutDir, ocispec.ImageLayoutFile), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "not json",
			write: func(t *testing.T, layoutDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(layoutDir, ocispec.ImageLayoutFile), []byte("not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unsupported version",
			write: func(t *testing.T, layoutDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(layoutDir, ocispec.ImageLayoutFile), []byte(`{"imageLayoutVersion":"2.0.0"}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			b := newLayoutBuilder(t)
			manifest, _ := b.image(nil, b.blob(testLayerType, []byte("tag layout file layer")))
			b.tag(manifest, "v1")
			tc.write(t, b.dir)
			tarball := b.tarball()

			wholeDirOut, wholeDirErr := runCheckCmd(t, "--oci-layout", b.dir)
			if wholeDirErr == nil {
				t.Fatalf("whole layout directory check passed, want layout problem:\n%s", wholeDirOut)
			}
			wholeDirLine := layoutInvalidLine(t, wholeDirOut)

			wholeTarOut, wholeTarErr := runCheckCmd(t, "--oci-layout", tarball)
			if wholeTarErr == nil {
				t.Fatalf("whole layout archive check passed, want layout problem:\n%s", wholeTarOut)
			}
			wholeTarLine := layoutInvalidLine(t, wholeTarOut)

			tagChecks := []struct {
				name     string
				args     []string
				wantLine string
			}{
				{"dir via --oci-layout", []string{"--oci-layout", b.dir + ":v1"}, wholeDirLine},
				{"dir via --oci-layout-path", []string{"--oci-layout-path", b.dir, "v1"}, wholeDirLine},
				{"tar via --oci-layout", []string{"--oci-layout", tarball + ":v1"}, wholeTarLine},
				{"tar via --oci-layout-path", []string{"--oci-layout-path", tarball, "v1"}, wholeTarLine},
			}
			for _, check := range tagChecks {
				t.Run(check.name, func(t *testing.T) {
					out, err := runCheckCmd(t, check.args...)
					if err == nil || !strings.Contains(err.Error(), "check failed: 1 layout problem") {
						t.Fatalf("tag check err = %v, want 1 layout problem\n%s", err, out)
					}
					for _, want := range []string{
						"Checked 3 nodes: 3 verified, 0 failed",
						"Layout problems: 1",
						check.wantLine,
					} {
						if !strings.Contains(out, want) {
							t.Errorf("output does not contain %q:\n%s", want, out)
						}
					}
					if strings.Count(out, "Layout problems: 1") != 1 {
						t.Errorf("output repeats the layout problem:\n%s", out)
					}
				})
			}

			for _, tcJSON := range []struct {
				name     string
				args     []string
				wantLine string
			}{
				{"json dir", []string{"--format", "json", "--oci-layout", b.dir + ":v1"}, wholeDirLine},
				{"json tar", []string{"--format", "json", "--oci-layout", tarball + ":v1"}, wholeTarLine},
			} {
				t.Run(tcJSON.name, func(t *testing.T) {
					stdout, _, err := runCheckCmdSplit(t, tcJSON.args...)
					if err == nil || !strings.Contains(err.Error(), "check failed: 1 layout problem") {
						t.Fatalf("tag check err = %v, want 1 layout problem", err)
					}
					got := decodeCheck(t, stdout)
					if got.OK || !got.Complete {
						t.Fatalf("result = %+v, want a complete failing check", got)
					}
					if len(got.Artifacts) != 1 {
						t.Fatalf("artifacts = %+v, want one", got.Artifacts)
					}
					if a := got.Artifacts[0]; !a.OK || a.Verified != 3 || len(a.Failures) != 0 {
						t.Errorf("artifact = %+v, want its 3 nodes verified", a)
					}
					if len(got.Problems) != 1 {
						t.Fatalf("problems = %+v, want one", got.Problems)
					}
					p := got.Problems[0]
					if p.Class != model.CheckClassInvalid || p.Path != ocispec.ImageLayoutFile {
						t.Errorf("problem = %+v, want invalid oci-layout", p)
					}
					if gotLine := "Invalid: oci-layout: " + p.Message; gotLine != tcJSON.wantLine {
						t.Errorf("json message = %q, want %q", gotLine, tcJSON.wantLine)
					}
				})
			}
		})
	}
}

func Test_check_tagLayoutProblemWithSeveralTags(t *testing.T) {
	b := newLayoutBuilder(t)
	manifest, _ := b.image(nil, b.blob(testLayerType, []byte("several tags layer")))
	b.tag(manifest, "v1")
	b.tag(manifest, "v2")
	if err := os.Remove(filepath.Join(b.dir, ocispec.ImageLayoutFile)); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCheckCmdSplit(t, "--format", "json", "--oci-layout", b.dir+":v1,v2")
	if err == nil || !strings.Contains(err.Error(), "check failed: 1 layout problem") {
		t.Fatalf("err = %v, want 1 layout problem", err)
	}
	got := decodeCheck(t, stdout)
	if got.OK || !got.Complete || len(got.Problems) != 1 {
		t.Fatalf("result = %+v, want one problem and a failing check", got)
	}
	if len(got.Artifacts) != 1 {
		t.Fatalf("artifacts = %+v, want one grouped artifact", got.Artifacts)
	}
	a := got.Artifacts[0]
	if !a.OK || a.Verified != 3 || len(a.Tags) != 2 || a.Tags[0] != "v1" || a.Tags[1] != "v2" {
		t.Errorf("artifact = %+v, want 3 verified nodes under tags v1 and v2", a)
	}
}

func Test_check_tagLayoutProblemWithNodeFailure(t *testing.T) {
	b := newLayoutBuilder(t)
	layer := b.blob(testLayerType, []byte("node and layout problem layer"))
	manifest, _ := b.image(nil, layer)
	b.tag(manifest, "v1")
	if err := os.Remove(b.blobPath(layer)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b.dir, ocispec.ImageLayoutFile)); err != nil {
		t.Fatal(err)
	}

	out, err := runCheckCmd(t, "--oci-layout", b.dir+":v1")
	if err == nil || !strings.Contains(err.Error(), "check failed: 1 of 3 nodes did not pass; 1 layout problems") {
		t.Fatalf("err = %v, want a combined node and layout failure\n%s", err, out)
	}
	for _, want := range []string{"Missing:", "Layout problems: 1", "Invalid: oci-layout:"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func Test_check_tagLayoutProblemWithSeveralArtifacts(t *testing.T) {
	newTwoArtifactLayout := func(t *testing.T, failFirst bool) *layoutBuilder {
		t.Helper()
		b := newLayoutBuilder(t)
		firstLayer := b.blob(testLayerType, []byte("first artifact layer"))
		first, _ := b.image(nil, firstLayer)
		second, _ := b.image(nil, b.blob(testLayerType, []byte("second artifact layer")))
		b.tag(first, "v1")
		b.tag(second, "v2")
		if failFirst {
			if err := os.Remove(b.blobPath(firstLayer)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Remove(filepath.Join(b.dir, ocispec.ImageLayoutFile)); err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("both artifacts pass", func(t *testing.T) {
		b := newTwoArtifactLayout(t, false)
		stdout, _, err := runCheckCmdSplit(t, "--format", "json", "--oci-layout", b.dir+":v1,v2")
		if err == nil || !strings.Contains(err.Error(), "check failed: 1 layout problem") {
			t.Fatalf("err = %v, want 1 layout problem", err)
		}
		got := decodeCheck(t, stdout)
		if got.OK || !got.Complete || len(got.Problems) != 1 {
			t.Fatalf("result = %+v, want one layout problem and a failing check", got)
		}
		if len(got.Artifacts) != 2 {
			t.Fatalf("artifacts = %+v, want two", got.Artifacts)
		}
		for _, a := range got.Artifacts {
			if !a.OK || a.Verified != 3 {
				t.Errorf("artifact = %+v, want its 3 nodes verified", a)
			}
		}
	})

	t.Run("one artifact fails", func(t *testing.T) {
		b := newTwoArtifactLayout(t, true)
		out, err := runCheckCmd(t, "--oci-layout", b.dir+":v1,v2")
		if err == nil || !strings.Contains(err.Error(), "check failed: 1 of 2 artifacts did not pass; 1 layout problems") {
			t.Fatalf("err = %v, want a combined artifact and layout failure\n%s", err, out)
		}
		for _, want := range []string{"Missing:", "Layout problems: 1", "Invalid: oci-layout:"} {
			if !strings.Contains(out, want) {
				t.Errorf("output does not contain %q:\n%s", want, out)
			}
		}
	})
}
