package api

import (
	"time"

	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
)

type queueDTO struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Pending int    `json:"pending"`
	Recent  int    `json:"recent"`
}

// itemDTO is the wire form of store.Item. Position, state, and queueId stay
// internal; the pending/recent split and the timestamp fields carry that
// information instead.
type itemDTO struct {
	ID            int64  `json:"id"`
	VideoID       string `json:"videoId"`
	Title         string `json:"title"`
	Author        string `json:"author"`
	Thumbnail     string `json:"thumbnail"`
	IsShort       bool   `json:"isShort"`
	StartSeconds  int    `json:"startSeconds"`
	AddedAt       string `json:"addedAt,omitempty"`
	WatchedAt     string `json:"watchedAt,omitempty"`
	WatchedReason string `json:"watchedReason,omitempty"`
}

type queuesResponse struct {
	Queues []queueDTO `json:"queues"`
}

type snapshotResponse struct {
	ID     string     `json:"id"`
	Label  string     `json:"label"`
	Queues []queueDTO `json:"queues"`
	Items  []itemDTO  `json:"items"`
	Recent []itemDTO  `json:"recent"`
}

type itemResponse struct {
	Item itemDTO `json:"item"`
}

type addResponse struct {
	Item        itemDTO `json:"item"`
	Duplicate   bool    `json:"duplicate"`
	Reactivated bool    `json:"reactivated"`
	Warning     *string `json:"warning"`
}

type addRequest struct {
	URL string `json:"url"`
}

type watchedRequest struct {
	Reason string `json:"reason"`
}

func queueToDTO(q service.QueueSummary) queueDTO {
	return queueDTO{ID: q.ID, Label: q.Label, Pending: q.Pending, Recent: q.Recent}
}

func queuesToDTO(queues []service.QueueSummary) []queueDTO {
	out := make([]queueDTO, 0, len(queues))
	for _, q := range queues {
		out = append(out, queueToDTO(q))
	}
	return out
}

func itemToDTO(item store.Item) itemDTO {
	dto := itemDTO{
		ID:           item.ID,
		VideoID:      item.VideoID,
		Title:        item.Title,
		Author:       item.Author,
		Thumbnail:    item.ThumbnailURL,
		IsShort:      item.IsShort,
		StartSeconds: item.StartSeconds,
	}
	if item.WatchedAt == nil {
		dto.AddedAt = time.Unix(item.AddedAt, 0).UTC().Format(time.RFC3339)
	} else {
		dto.WatchedAt = time.Unix(*item.WatchedAt, 0).UTC().Format(time.RFC3339)
		dto.WatchedReason = item.WatchedReason
	}
	return dto
}

func itemsToDTO(items []store.Item) []itemDTO {
	out := make([]itemDTO, 0, len(items))
	for _, item := range items {
		out = append(out, itemToDTO(item))
	}
	return out
}

func snapshotToDTO(snap service.Snapshot) snapshotResponse {
	return snapshotResponse{
		ID:     snap.ID,
		Label:  snap.Label,
		Queues: queuesToDTO(snap.Queues),
		Items:  itemsToDTO(snap.Items),
		Recent: itemsToDTO(snap.Recent),
	}
}
