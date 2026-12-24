package source

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/wloophq/wloop/pkg/plugin/source/pb"
)

const (
	// maxRequest is the largest request the host reads from a plugin.
	maxRequest = 4 << 20
	// reportBatch is the size a Report call aims to stay under; a larger
	// snapshot goes in a call of its own.
	reportBatch = 1 << 20
)

// reportBatches are the snapshots in order, split so that each batch fits a
// request. The error names each snapshot no request fits, which is in none.
// No snapshot is one empty batch.
func reportBatches(snapshots []Snapshot) ([][]*pb.Snapshot, error) {
	var out [][]*pb.Snapshot
	var batch []*pb.Snapshot
	var errs []error
	size := 0
	for _, s := range snapshots {
		w := snapshotPB(s)
		n := protowire.SizeTag(1) + protowire.SizeBytes(proto.Size(w))
		if n > maxRequest {
			errs = append(errs, fmt.Errorf("the snapshot of %s is %d bytes, over the %d a report carries", s.Unit.Key, n, maxRequest))
			continue
		}
		if len(batch) > 0 && size+n > reportBatch {
			out = append(out, batch)
			batch, size = nil, 0
		}
		batch = append(batch, w)
		size += n
	}
	if len(batch) > 0 || len(snapshots) == 0 {
		out = append(out, batch)
	}
	return out, errors.Join(errs...)
}
