package maintenance

import (
	"errors"
	"strings"
	"testing"
)

func TestCloudImagePartitionRoles(t *testing.T) {
	c, pin := request(t)
	m := c.Machines["beacon"]
	m.Identity.Disk = "/dev/sda"
	c.Machines["beacon"] = m
	s := fixture(t, pin)
	s.output[disks] = strings.ReplaceAll(s.output[disks], "vda", "sda")
	const root = "4f68bce3-e8cd-4db1-96e7-fbcaf984b709"
	s.output[volumes] = record(volumes, "sda", `{"dev_path":"/dev/sda","name":"gpt","type":"disk","size":42949672960}`) +
		record(volumes, "sda1", `{"dev_path":"/dev/sda1","name":"ext4","type":"partition","parent":"sda","parent_dev_path":"/dev/sda","size":42814406656,"offset":134217728,"partition_uuid":"cfed32c6-0580-427c-8e97-2f96d821fa74","partition_type":"`+root+`","partition_index":1}`) +
		record(volumes, "sda14", `{"dev_path":"/dev/sda14","type":"partition","parent":"sda","parent_dev_path":"/dev/sda","size":3145728,"offset":1048576,"partition_uuid":"cfed32c6-0580-427c-8e97-2f96d821fa75","partition_type":"21686148-6449-6e6f-744e-656564454649","partition_index":14}`) +
		record(volumes, "sda15", `{"dev_path":"/dev/sda15","name":"vfat","type":"partition","parent":"sda","parent_dev_path":"/dev/sda","size":130023424,"offset":4194304,"partition_uuid":"cfed32c6-0580-427c-8e97-2f96d821fa76","partition_type":"c12a7328-f81f-11d2-ba4b-00a0c93ec93b","partition_index":15}`)
	a := s.review(c)
	if a.Facts.Partitions != 3 || a.Facts.Identity.Disk != "/dev/sda" {
		t.Fatal("expected all three cloud image partitions on the selected disk")
	}
	original := s.output[volumes]
	for _, invalid := range []string{"b921b045-1df0-41c3-af44-4c6f280d3fae", "21686148-6449-6e6f-744e-656564454649", ""} {
		s.output[volumes] = strings.Replace(original, root, invalid, 1)
		if _, err := inspect(t.Context(), c, pin, s.factory); !errors.Is(err, ErrUnsafe) {
			t.Fatal("ext4 alone masked an invalid root partition type", err)
		}
	}
}
