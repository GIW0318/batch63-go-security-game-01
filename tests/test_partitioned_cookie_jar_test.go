package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-16"
)

var jarNow = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

func newJar(maxCookies, maxPartitions int) *impl.PartitionedCookieJar {
	j := impl.NewPartitionedCookieJar(impl.JarConfig{
		MaxCookiesPerPartition: maxCookies,
		MaxPartitions:          maxPartitions,
	})
	j.SetNow(jarNow)
	return j
}

func mustKey(t *testing.T, j *impl.PartitionedCookieJar, top, embedded string) impl.PartitionKey {
	t.Helper()
	key, err := j.NormalizePartition(top, embedded)
	if err != nil {
		t.Fatalf("NormalizePartition(%q, %q) failed: %v", top, embedded, err)
	}
	return key
}

func mustWrite(t *testing.T, j *impl.PartitionedCookieJar, key impl.PartitionKey, name, value string) impl.PartitionedCookie {
	t.Helper()
	cookie, err := j.Write(key, name, value)
	if err != nil {
		t.Fatalf("Write(%+v, %q) failed: %v", key, name, err)
	}
	return cookie
}

func TestNormalizePartitionLowercasesAndDropsDefaultPorts(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "HTTPS://News.Example:443", "https://Embed.Example:443")
	if key.TopLevelSite != "https://news.example" || key.EmbeddedSite != "https://embed.example" {
		t.Fatalf("normalized https partition = %+v", key)
	}
	httpKey := mustKey(t, j, "HTTP://News.Example:80", "http://Embed.Example:8080/path?x=1")
	if httpKey.TopLevelSite != "http://news.example" || httpKey.EmbeddedSite != "http://embed.example:8080" {
		t.Fatalf("normalized http partition = %+v", httpKey)
	}
	if _, err := j.NormalizePartition("https://news.example", ""); !errors.Is(err, impl.ErrPartitionRequired) {
		t.Fatalf("missing embedded site error = %v, want ErrPartitionRequired", err)
	}
	if _, err := j.NormalizePartition(" ", "https://embed.example"); !errors.Is(err, impl.ErrPartitionRequired) {
		t.Fatalf("blank top-level site error = %v, want ErrPartitionRequired", err)
	}
}

func TestWriteRequiresSitesNameAndValue(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	if _, err := j.Write(impl.PartitionKey{TopLevelSite: "https://alpha.example"}, "sid", "v1"); !errors.Is(err, impl.ErrPartitionRequired) {
		t.Fatalf("missing embedded site write error = %v, want ErrPartitionRequired", err)
	}
	if _, err := j.Write(key, " ", "v1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank cookie name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := j.Write(key, "sid", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty cookie value error = %v, want ErrInvalidRequest", err)
	}
	if stats := j.Stats(); stats.Cookies != 0 || stats.Partitions != 0 {
		t.Fatalf("stats after rejected writes = %+v, want an empty jar", stats)
	}
}

func TestWriteStoresDigestAtFirstGeneration(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	cookie := mustWrite(t, j, key, "sid", "session-value-1")
	if cookie.Name != "sid" || cookie.Partition != key {
		t.Fatalf("cookie identity = %+v, want sid in %+v", cookie, key)
	}
	if cookie.ValueDigest == "" || cookie.ValueDigest == "session-value-1" {
		t.Fatalf("value digest = %q, want a non-empty digest that is not the raw value", cookie.ValueDigest)
	}
	if cookie.Generation != 1 {
		t.Fatalf("generation = %d, want 1", cookie.Generation)
	}
	if !cookie.WrittenAt.Equal(jarNow) {
		t.Fatalf("written at = %v, want %v", cookie.WrittenAt, jarNow)
	}
	if stats := j.Stats(); stats.Partitions != 1 || stats.Cookies != 1 {
		t.Fatalf("stats = %+v, want one partition and one cookie", stats)
	}
}

func TestReadRequiresExactPartition(t *testing.T) {
	j := newJar(4, 8)
	first := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	second := mustKey(t, j, "https://beta.example", "https://embed.beta.example")
	written := mustWrite(t, j, first, "sid", "v1")
	got, ok := j.Read(first, "sid")
	if !ok || got.ValueDigest != written.ValueDigest {
		t.Fatalf("Read in the writing partition = %+v/%v, want %q", got, ok, written.ValueDigest)
	}
	if _, ok := j.Read(second, "sid"); ok {
		t.Fatal("Read in another partition returned a result")
	}
	if _, ok := j.Read(first, "token"); ok {
		t.Fatal("Read of an unwritten cookie returned a result")
	}
}

func TestRewriteSameNameKeepsSingleRecord(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	first := mustWrite(t, j, key, "sid", "v1")
	second := mustWrite(t, j, key, "sid", "v2")
	if second.Generation != 1 {
		t.Fatalf("generation after rewrite = %d, want 1", second.Generation)
	}
	if second.ValueDigest == first.ValueDigest {
		t.Fatal("rewrite kept the old value digest")
	}
	if stats := j.Stats(); stats.Cookies != 1 || stats.Partitions != 1 {
		t.Fatalf("stats after rewrite = %+v, want one cookie in one partition", stats)
	}
}

func TestCookieBudgetPerPartition(t *testing.T) {
	j := newJar(2, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	mustWrite(t, j, key, "sid", "v1")
	mustWrite(t, j, key, "token", "v2")
	if _, err := j.Write(key, "extra", "v3"); !errors.Is(err, impl.ErrCookieBudget) {
		t.Fatalf("third cookie error = %v, want ErrCookieBudget", err)
	}
	mustWrite(t, j, key, "sid", "v4")
	stats := j.Stats()
	if stats.Cookies != 2 || stats.RejectedWrites != 1 {
		t.Fatalf("stats at cookie budget = %+v, want two cookies and one rejection", stats)
	}
}

func TestPartitionBudgetBlocksNewPartitions(t *testing.T) {
	j := newJar(4, 1)
	first := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	second := mustKey(t, j, "https://beta.example", "https://embed.beta.example")
	mustWrite(t, j, first, "sid", "v1")
	if _, err := j.Write(second, "sid", "v2"); !errors.Is(err, impl.ErrPartitionBudget) {
		t.Fatalf("second partition error = %v, want ErrPartitionBudget", err)
	}
	mustWrite(t, j, first, "token", "v3")
	stats := j.Stats()
	if stats.Partitions != 1 || stats.Cookies != 2 || stats.RejectedWrites != 1 {
		t.Fatalf("stats at partition budget = %+v, want one partition and two cookies", stats)
	}
}

func TestDeleteRemovesOnlyNamedCookie(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	mustWrite(t, j, key, "sid", "v1")
	mustWrite(t, j, key, "token", "v2")
	if err := j.Delete(key, "sid"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, ok := j.Read(key, "sid"); ok {
		t.Fatal("deleted cookie is still readable")
	}
	if _, ok := j.Read(key, "token"); !ok {
		t.Fatal("deleting one cookie removed a different cookie")
	}
	if err := j.Delete(key, "sid"); !errors.Is(err, impl.ErrCookieNotFound) {
		t.Fatalf("second delete error = %v, want ErrCookieNotFound", err)
	}
	if stats := j.Stats(); stats.Cookies != 1 || stats.Partitions != 1 {
		t.Fatalf("stats after delete = %+v, want one cookie in one partition", stats)
	}
}

func TestDeletePartitionReleasesPartition(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	mustWrite(t, j, key, "sid", "v1")
	mustWrite(t, j, key, "token", "v2")
	if err := j.DeletePartition(key); err != nil {
		t.Fatalf("DeletePartition failed: %v", err)
	}
	if _, ok := j.Read(key, "sid"); ok {
		t.Fatal("cookie survived its partition deletion")
	}
	if stats := j.Stats(); stats.Partitions != 0 || stats.Cookies != 0 {
		t.Fatalf("stats after partition deletion = %+v, want an empty jar", stats)
	}
	if err := j.DeletePartition(key); !errors.Is(err, impl.ErrPartitionNotFound) {
		t.Fatalf("second partition deletion error = %v, want ErrPartitionNotFound", err)
	}
}

func TestRotateGenerationRetiresCookies(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	mustWrite(t, j, key, "sid", "v1")
	generation, err := j.RotateGeneration(key)
	if err != nil || generation != 2 {
		t.Fatalf("RotateGeneration = %d/%v, want 2", generation, err)
	}
	if _, ok := j.Read(key, "sid"); ok {
		t.Fatal("cookie written in the retired generation is still readable")
	}
	if stats := j.Stats(); stats.Cookies != 0 || stats.Partitions != 1 {
		t.Fatalf("stats after rotation = %+v, want an empty retained partition", stats)
	}
	fresh := mustWrite(t, j, key, "sid", "v2")
	if fresh.Generation != 2 {
		t.Fatalf("generation of the fresh cookie = %d, want 2", fresh.Generation)
	}
	generation, err = j.RotateGeneration(key)
	if err != nil || generation != 3 {
		t.Fatalf("second RotateGeneration = %d/%v, want 3", generation, err)
	}
}

func TestStatsTracksRejectedWrites(t *testing.T) {
	j := newJar(1, 1)
	first := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	second := mustKey(t, j, "https://beta.example", "https://embed.beta.example")
	mustWrite(t, j, first, "sid", "v1")
	if _, err := j.Write(first, "token", "v2"); !errors.Is(err, impl.ErrCookieBudget) {
		t.Fatalf("cookie budget error = %v, want ErrCookieBudget", err)
	}
	if _, err := j.Write(second, "sid", "v3"); !errors.Is(err, impl.ErrPartitionBudget) {
		t.Fatalf("partition budget error = %v, want ErrPartitionBudget", err)
	}
	if _, err := j.Write(first, " ", "v4"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	stats := j.Stats()
	if stats.Partitions != 1 || stats.Cookies != 1 || stats.RejectedWrites != 2 {
		t.Fatalf("stats = %+v, want one partition, one cookie and two rejections", stats)
	}
}

func TestConcurrentWriteSameCookieSingleRecord(t *testing.T) {
	j := newJar(16, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := j.Write(key, "sid", fmt.Sprintf("value-%d", i))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent write error = %v, want nil", err)
		}
	}
	if stats := j.Stats(); stats.Cookies != 1 || stats.Partitions != 1 {
		t.Fatalf("stats after concurrent writes = %+v, want one cookie", stats)
	}
	cookie, ok := j.Read(key, "sid")
	if !ok || cookie.ValueDigest == "" {
		t.Fatalf("Read after concurrent writes = %+v/%v, want a stored digest", cookie, ok)
	}
}

func TestSnapshotRestorePreservesGenerations(t *testing.T) {
	j := newJar(4, 8)
	first := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	second := mustKey(t, j, "https://beta.example", "https://embed.beta.example")
	mustWrite(t, j, first, "old", "v1")
	if _, err := j.RotateGeneration(first); err != nil {
		t.Fatalf("RotateGeneration failed: %v", err)
	}
	mustWrite(t, j, first, "sid", "v2")
	mustWrite(t, j, second, "token", "v3")
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJar(4, 8)
	restored.SetNow(jarNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != j.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), j.Config())
	}
	if restored.Stats() != j.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), j.Stats())
	}
	if _, ok := restored.Read(first, "old"); ok {
		t.Fatal("restored jar revived a retired cookie")
	}
	kept, ok := restored.Read(first, "sid")
	if !ok || kept.Generation != 2 {
		t.Fatalf("restored live cookie = %+v/%v, want generation 2", kept, ok)
	}
	if _, ok := restored.Read(second, "token"); !ok {
		t.Fatal("restored jar lost a live cookie of another partition")
	}
	generation, err := restored.RotateGeneration(first)
	if err != nil || generation != 3 {
		t.Fatalf("rotation after restore = %d/%v, want 3", generation, err)
	}
}

func TestRestoreRejectsMalformedKeepsState(t *testing.T) {
	j := newJar(4, 8)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	written := mustWrite(t, j, key, "sid", "v1")
	if err := j.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := j.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	got, ok := j.Read(key, "sid")
	if !ok || got.ValueDigest != written.ValueDigest {
		t.Fatalf("cookie after a rejected restore = %+v/%v, want %q", got, ok, written.ValueDigest)
	}
}

func TestClockAndConfig(t *testing.T) {
	j := impl.NewPartitionedCookieJar(impl.JarConfig{MaxCookiesPerPartition: 3, MaxPartitions: 5})
	if j.Config().MaxCookiesPerPartition != 3 || j.Config().MaxPartitions != 5 {
		t.Fatalf("Config = %+v, want bounds 3 and 5", j.Config())
	}
	j.SetNow(jarNow)
	key := mustKey(t, j, "https://alpha.example", "https://embed.alpha.example")
	first := mustWrite(t, j, key, "sid", "v1")
	if !first.WrittenAt.Equal(jarNow) {
		t.Fatalf("first write time = %v, want %v", first.WrittenAt, jarNow)
	}
	late := jarNow.Add(90 * time.Minute)
	j.SetNow(late)
	second := mustWrite(t, j, key, "token", "v2")
	if !second.WrittenAt.Equal(late) {
		t.Fatalf("second write time = %v, want %v", second.WrittenAt, late)
	}
	if stats := j.Stats(); stats.Cookies != 2 {
		t.Fatalf("stats = %+v, want two cookies", stats)
	}
}
