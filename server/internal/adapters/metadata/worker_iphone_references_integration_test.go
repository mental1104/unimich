package metadata

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerIphoneReferenceImagesAgainstTypeScript 使用真实ExifTool/文件，与原严格读取及配方逐字段比较。
func TestWorkerIphoneReferenceImagesAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_IPHONE_REFERENCE_IMAGE_TEST") != "isolated" {
		t.Skip("isolated reference image runner required")
	}
	var input struct {
		Binary string
		Cases  []struct {
			Name, Path         string
			Want               ports.WorkerIphoneReferenceImage
			Error, Unsupported bool
			Message            string
		}
		Canonical []struct {
			Tags json.RawMessage
			Hash string
		}
		Recipes []struct {
			Phone, Source, Checksum string
			Error                   bool
		}
	}
	raw, err := os.ReadFile("/tmp/worker-iphone-references-image-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	exif, err := NewWorkerMetadataExif(input.Binary)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := NewWorkerIphoneReferenceReader(exif, storage.WorkerIphoneReferenceImageFiles{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputs := []any{}
	for _, row := range input.Cases {
		got, err := reader.ReadWorkerIphoneReferenceImage(ctx, row.Path)
		if row.Error {
			if err == nil {
				t.Fatalf("%s expected rejection", row.Name)
			}
			var unsupported *ports.WorkerIphoneReferenceUnsupportedImage
			if errors.As(err, &unsupported) != row.Unsupported {
				t.Fatalf("%s unsupported classification differs: %v", row.Name, err)
			}
			if row.Message != "" && err.Error() != row.Message {
				t.Fatalf("%s error %q want %q", row.Name, err.Error(), row.Message)
			}
			outputs = append(outputs, map[string]any{"Name": row.Name, "Error": true, "Unsupported": row.Unsupported})
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", row.Name, err)
		}
		if !reflect.DeepEqual(got, row.Want) {
			t.Fatalf("%s evidence differs\ngot %#v\nwant %#v", row.Name, got, row.Want)
		}
		outputs = append(outputs, map[string]any{"Name": row.Name, "Want": got})
	}
	for i, row := range input.Canonical {
		value, err := workerIphoneReferenceDecode(json.NewDecoder(bytes.NewReader(row.Tags)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := workerIphoneReferenceMetadataHash(value.(*workerIphoneReferenceObject))
		if err != nil || got != row.Hash {
			t.Fatalf("canonical %d got %s want %s err %v", i, got, row.Hash, err)
		}
	}
	for i, row := range input.Recipes {
		phone, err := os.ReadFile(row.Phone)
		if err != nil {
			t.Fatal(err)
		}
		source, err := os.ReadFile(row.Source)
		if err != nil {
			t.Fatal(err)
		}
		recipe, err := domain.CreateWorkerIphoneReferenceRecovery(phone, source)
		if row.Error {
			if err == nil {
				t.Fatalf("recipe %d expected incompatible images", i)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		restored, err := domain.RestoreBackupImage(source, recipe)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha1.Sum(restored)
		if hex.EncodeToString(sum[:]) != row.Checksum {
			t.Fatal("recovery changed phone bytes")
		}
	}
	out, err := json.Marshal(outputs)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-iphone-references-image-go.json", out, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("Matched %d original strict images, %d canonical hashes, %d actual two-source recovery cases", len(input.Cases), len(input.Canonical), len(input.Recipes))
}
