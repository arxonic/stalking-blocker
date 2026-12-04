package bot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"

	"github.com/arxonic/stalking-blocker/internal/store"
)

// saveHistory сохраняет переписку с аккаунтом (до evidence.history_limit
// сообщений) и возвращает, сколько сообщений добавлено в базу.
func (b *Bot) saveHistory(ctx context.Context, t target) (int, error) {
	limit := b.cfg.Evidence.HistoryLimit
	saved, seen, offsetID := 0, 0, 0
	for seen < limit {
		batch := min(100, limit-seen)
		res, err := b.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:     t.peer(),
			OffsetID: offsetID,
			Limit:    batch,
		})
		if err != nil {
			return saved, err
		}
		msgs, _ := unpackMessages(res)
		for _, mc := range msgs {
			seen++
			offsetID = mc.GetID() // история идёт от новых к старым
			m, ok := mc.(*tg.Message)
			if !ok {
				continue
			}
			added, err := b.saveMessage(ctx, t.ID, m)
			if err != nil {
				return saved, err
			}
			if added {
				saved++
			}
		}
		if len(msgs) < batch {
			break
		}
	}
	return saved, nil
}

// saveMessage сохраняет сообщение и его медиа. Возвращает false, если оно
// уже было в базе.
func (b *Bot) saveMessage(ctx context.Context, userID int64, m *tg.Message) (bool, error) {
	exists, err := b.store.HasMessage(ctx, userID, m.ID)
	if err != nil || exists {
		return false, err
	}
	mediaType, mediaPath := b.saveMedia(ctx, userID, m)
	return true, b.store.SaveMessage(ctx, store.Message{
		UserID:    userID,
		MsgID:     m.ID,
		Out:       m.Out,
		Date:      time.Unix(int64(m.Date), 0),
		Text:      m.Message,
		MediaType: mediaType,
		MediaPath: mediaPath,
	})
}

// saveMedia скачивает фото или документ (голосовое, видео, файл, стикер)
// в media/<user_id>/. Ошибка скачивания не мешает сохранить текст.
func (b *Bot) saveMedia(ctx context.Context, userID int64, m *tg.Message) (mediaType, path string) {
	media, ok := m.GetMedia()
	if !ok || media == nil {
		return "", ""
	}
	mediaType = media.TypeName()
	if !b.cfg.Evidence.DownloadMedia {
		return mediaType, ""
	}
	loc, name, size, ok := mediaLocation(media)
	if !ok {
		return mediaType, ""
	}
	if limit := int64(b.cfg.Evidence.MaxMediaMB) << 20; limit > 0 && size > limit {
		return mediaType + " (больше лимита, не скачано)", ""
	}

	dir := filepath.Join(b.cfg.MediaDir(), strconv.FormatInt(userID, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.log.Error("не удалось создать папку для медиа", "dir", dir, "err", err)
		return mediaType, ""
	}
	path = filepath.Join(dir, fmt.Sprintf("%d_%s", m.ID, name))
	if _, err := downloader.NewDownloader().Download(b.api, loc).ToPath(ctx, path); err != nil {
		b.log.Error("не удалось скачать медиа", "user_id", userID, "msg_id", m.ID, "err", err)
		return mediaType + " (не скачано)", ""
	}
	return mediaType, path
}

func mediaLocation(media tg.MessageMediaClass) (loc tg.InputFileLocationClass, name string, size int64, ok bool) {
	switch m := media.(type) {
	case *tg.MessageMediaPhoto:
		p, ok := m.GetPhoto()
		if !ok {
			return nil, "", 0, false
		}
		photo, ok := p.(*tg.Photo)
		if !ok {
			return nil, "", 0, false
		}
		thumb, size := largestPhotoSize(photo.Sizes)
		if thumb == "" {
			return nil, "", 0, false
		}
		return &tg.InputPhotoFileLocation{
			ID:            photo.ID,
			AccessHash:    photo.AccessHash,
			FileReference: photo.FileReference,
			ThumbSize:     thumb,
		}, "photo.jpg", int64(size), true

	case *tg.MessageMediaDocument:
		d, ok := m.GetDocument()
		if !ok {
			return nil, "", 0, false
		}
		doc, ok := d.(*tg.Document)
		if !ok {
			return nil, "", 0, false
		}
		return &tg.InputDocumentFileLocation{
			ID:            doc.ID,
			AccessHash:    doc.AccessHash,
			FileReference: doc.FileReference,
		}, documentName(doc), doc.Size, true
	}
	return nil, "", 0, false
}

// largestPhotoSize выбирает самый большой размер фото.
func largestPhotoSize(sizes []tg.PhotoSizeClass) (thumbType string, size int) {
	bestArea := 0
	for _, s := range sizes {
		switch s := s.(type) {
		case *tg.PhotoSize:
			if a := s.W * s.H; a > bestArea {
				thumbType, size, bestArea = s.Type, s.Size, a
			}
		case *tg.PhotoSizeProgressive:
			if a := s.W * s.H; a > bestArea && len(s.Sizes) > 0 {
				thumbType, size, bestArea = s.Type, s.Sizes[len(s.Sizes)-1], a
			}
		}
	}
	return thumbType, size
}

var extByMime = map[string]string{
	"audio/ogg":               ".ogg",
	"audio/mpeg":              ".mp3",
	"audio/mp4":               ".m4a",
	"video/mp4":               ".mp4",
	"video/webm":              ".webm",
	"image/jpeg":              ".jpg",
	"image/png":               ".png",
	"image/webp":              ".webp",
	"image/gif":               ".gif",
	"application/pdf":         ".pdf",
	"application/x-tgsticker": ".tgs",
}

// documentName — безопасное имя файла: имя из сообщения без путей,
// либо тип документа и расширение по MIME.
func documentName(doc *tg.Document) string {
	kind := "file"
	for _, a := range doc.Attributes {
		switch a := a.(type) {
		case *tg.DocumentAttributeFilename:
			if name := sanitizeFileName(a.FileName); name != "" {
				return name
			}
		case *tg.DocumentAttributeAudio:
			if a.Voice {
				kind = "voice"
			} else {
				kind = "audio"
			}
		case *tg.DocumentAttributeVideo:
			if a.RoundMessage {
				kind = "video_note"
			} else {
				kind = "video"
			}
		case *tg.DocumentAttributeSticker:
			kind = "sticker"
		}
	}
	ext, ok := extByMime[doc.MimeType]
	if !ok {
		ext = ".bin"
	}
	return kind + ext
}

// sanitizeFileName убирает из имени, присланного собеседником, пути и
// управляющие символы, чтобы файл нельзя было записать за пределы папки.
func sanitizeFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if r := []rune(name); len(r) > 100 {
		name = string(r[len(r)-100:])
	}
	return name
}
