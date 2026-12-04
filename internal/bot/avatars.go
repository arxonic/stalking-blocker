package bot

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg" // фото профиля в Telegram — JPEG
	_ "image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"

	"github.com/arxonic/stalking-blocker/internal/imagehash"
	"github.com/arxonic/stalking-blocker/internal/store"
)

// avatar — скачанное фото профиля. Пока решение не принято, оно хранится
// только в памяти: фото обычных людей на диск не попадают.
type avatar struct {
	PhotoID int64
	Hash    uint64
	Data    []byte
}

type cachedAvatars struct {
	photoID int64 // текущее фото профиля на момент скачивания
	avatars []avatar
}

// fetchAvatars скачивает до known_photo.max_photos фото профиля и считает хэши.
// Пока текущее фото профиля не меняется, повторно не скачивает.
func (b *Bot) fetchAvatars(ctx context.Context, t target) ([]avatar, error) {
	if !t.HasPhoto || t.AccessHash == 0 {
		return nil, nil
	}
	if c, ok := b.avatarCache[t.ID]; ok && c.photoID == t.PhotoID {
		return c.avatars, nil
	}
	avatars, err := b.downloadAvatars(ctx, t)
	if err != nil {
		return nil, err
	}
	if len(b.avatarCache) >= 500 {
		clear(b.avatarCache)
	}
	b.avatarCache[t.ID] = cachedAvatars{photoID: t.PhotoID, avatars: avatars}
	return avatars, nil
}

func (b *Bot) downloadAvatars(ctx context.Context, t target) ([]avatar, error) {
	res, err := b.api.PhotosGetUserPhotos(ctx, &tg.PhotosGetUserPhotosRequest{
		UserID: &tg.InputUser{UserID: t.ID, AccessHash: t.AccessHash},
		Limit:  b.cfg.Scoring.KnownPhoto.MaxPhotos,
	})
	if err != nil {
		return nil, fmt.Errorf("список фото профиля: %w", err)
	}
	var photos []tg.PhotoClass
	switch r := res.(type) {
	case *tg.PhotosPhotos:
		photos = r.Photos
	case *tg.PhotosPhotosSlice:
		photos = r.Photos
	}

	var out []avatar
	for _, pc := range photos {
		p, ok := pc.(*tg.Photo)
		if !ok {
			continue
		}
		thumb, _ := largestPhotoSize(p.Sizes)
		if thumb == "" {
			continue
		}
		var buf bytes.Buffer
		loc := &tg.InputPhotoFileLocation{
			ID:            p.ID,
			AccessHash:    p.AccessHash,
			FileReference: p.FileReference,
			ThumbSize:     thumb,
		}
		if _, err := downloader.NewDownloader().Download(b.api, loc).Stream(ctx, &buf); err != nil {
			b.log.Warn("не удалось скачать фото профиля", "user_id", t.ID, "photo_id", p.ID, "err", err)
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(buf.Bytes()))
		if err != nil {
			b.log.Warn("не удалось прочитать фото профиля", "user_id", t.ID, "photo_id", p.ID, "err", err)
			continue
		}
		out = append(out, avatar{PhotoID: p.ID, Hash: imagehash.DHash(img), Data: buf.Bytes()})
	}
	return out, nil
}

// persistAvatars сохраняет фото в media/<id>/ и их хэши в базу.
// Возвращает, сколько фото сохранено.
func (b *Bot) persistAvatars(ctx context.Context, userID int64, avatars []avatar) int {
	if len(avatars) == 0 {
		return 0
	}
	dir := filepath.Join(b.cfg.MediaDir(), strconv.FormatInt(userID, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.log.Error("не удалось создать папку для фото", "dir", dir, "err", err)
	}
	saved := 0
	for _, a := range avatars {
		path := filepath.Join(dir, fmt.Sprintf("avatar_%d.jpg", a.PhotoID))
		if err := os.WriteFile(path, a.Data, 0o600); err != nil {
			b.log.Error("не удалось записать фото", "path", path, "err", err)
			path = ""
		}
		err := b.store.SaveAvatar(ctx, store.Avatar{UserID: userID, PhotoID: a.PhotoID, Hash: a.Hash, Path: path})
		if err != nil {
			b.log.Error("не удалось записать фото в базу", "user_id", userID, "err", err)
			continue
		}
		saved++
	}
	return saved
}

// photoHashes — хэши фото аккаунта: сохранённые в базе плюс текущее фото,
// если его там ещё нет (скачивается и сохраняется).
func (b *Bot) photoHashes(ctx context.Context, t target) ([]uint64, error) {
	stored, err := b.store.AvatarsOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	hashes := make([]uint64, 0, len(stored))
	for _, a := range stored {
		hashes = append(hashes, a.Hash)
	}
	known := slices.ContainsFunc(stored, func(a store.Avatar) bool { return a.PhotoID == t.PhotoID })
	if t.PhotoID != 0 && !known {
		fresh, err := b.fetchAvatars(ctx, t)
		if err != nil {
			b.log.Warn("не удалось обновить фото профиля", "user_id", t.ID, "err", err)
		}
		b.persistAvatars(ctx, t.ID, fresh)
		hashes = append(hashes, hashesOf(fresh)...)
	}
	return hashes, nil
}

func hashesOf(avatars []avatar) []uint64 {
	out := make([]uint64, len(avatars))
	for i, a := range avatars {
		out[i] = a.Hash
	}
	return out
}
