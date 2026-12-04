package handler

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"movara/internal/clock"
	"movara/internal/middleware"
	"movara/internal/models"
	"movara/internal/service"
)

// scanForm: state form scan di halaman Input Mutasi.
type scanForm struct {
	Barcode     string
	InputMode   string
	Product     *models.Product // hasil lookup (hanya untuk tampilan)
	ProductName string
	Qty         int
	BA          string
	Direction   string
	Error       string
	Success     string
	Warning     string
	WAURL       string // link WhatsApp "produk belum terdaftar"
}

type inputSummary struct {
	Qty          int
	Transactions int
	NewProducts  int
}

type productRequestView struct {
	Rows      []models.ProductRequest
	Total     int64
	Page      int
	Pages     int
	PerPage   int
	From      int
	To        int
	PageItems []productPageItem
	PrevURL   string
	NextURL   string
	FirstURL  string
	LastURL   string
	Date      string
	Query     string
}

func normalizeInputMode(mode string) string {
	if strings.TrimSpace(mode) == "manual" {
		return "manual"
	}
	return "scanner"
}

type historyView struct {
	Rows          []models.Mutation
	TotalQty      int
	Total         int
	Page          int
	Pages         int
	PerPage       int
	PrevURL       string
	NextURL       string
	FirstURL      string
	LastURL       string
	PageItems     []productPageItem
	Query         string
	Date          string
	Direction     string
	CurrentUserID uint
}

type MutationHandler struct {
	r   *Renderer
	svc *service.MutationService
	db  *gorm.DB
}

func NewMutationHandler(r *Renderer, svc *service.MutationService, db *gorm.DB) *MutationHandler {
	return &MutationHandler{r: r, svc: svc, db: db}
}

func (h *MutationHandler) productRequestPage(c *gin.Context, u *models.User, direction, path string) productRequestView {
	perPage, _ := strconv.Atoi(c.Query("product_per_page"))
	if perPage != 10 && perPage != 30 && perPage != 50 {
		perPage = 10
	}
	page, _ := strconv.Atoi(c.Query("product_page"))
	if page < 1 {
		page = 1
	}

	query := h.db.Where("outlet_id = ?", *u.OutletID)
	if u.CategoryID != nil {
		query = query.Where("category_id = ?", *u.CategoryID)
	}
	date := strings.TrimSpace(c.Query("product_date"))
	if _, err := time.ParseInLocation("2006-01-02", date, clock.WIB); err != nil {
		date = clock.Now().Format("2006-01-02")
	}
	day, _ := time.ParseInLocation("2006-01-02", date, clock.WIB)
	query = query.Where("requested_at >= ? AND requested_at < ?", day, day.AddDate(0, 0, 1))
	search := strings.TrimSpace(c.Query("product_q"))
	if search != "" {
		like := "%" + search + "%"
		query = query.Where("(product_name LIKE ? OR barcode LIKE ?)", like, like)
	}
	var total int64
	query.Model(&models.ProductRequest{}).Count(&total)
	pages := int((total + int64(perPage) - 1) / int64(perPage))
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}

	var rows []models.ProductRequest
	query.Preload("Outlet").Preload("User").Preload("Category").
		Order("requested_at desc").Offset((page - 1) * perPage).Limit(perPage).Find(&rows)

	pageURL := func(target int) string {
		v := url.Values{
			"direction":        []string{direction},
			"product_page":     []string{strconv.Itoa(target)},
			"product_per_page": []string{strconv.Itoa(perPage)},
			"tab":              []string{"product-requests"},
			"product_date":     []string{date},
			"product_q":        []string{search},
		}
		return path + "?" + v.Encode() + "#history-product-requests"
	}
	from, to := 0, 0
	if total > 0 {
		from = (page-1)*perPage + 1
		to = from + len(rows) - 1
	}
	view := productRequestView{
		Rows: rows, Total: total, Page: page, Pages: pages, PerPage: perPage,
		From: from, To: to, PageItems: buildProductPageItems(page, pages, pageURL),
		FirstURL: pageURL(1), LastURL: pageURL(pages),
		Date: date, Query: search,
	}
	if page > 1 {
		view.PrevURL = pageURL(page - 1)
	}
	if page < pages {
		view.NextURL = pageURL(page + 1)
	}
	return view
}

func (h *MutationHandler) lastTodayBA(u *models.User) string {
	if u == nil || u.OutletID == nil {
		return ""
	}
	from, to := clock.DayBounds(clock.Now())
	var mutation models.Mutation
	if h.db.Where("user_id = ? AND outlet_id = ? AND created_at >= ? AND created_at < ? AND ba_name IS NOT NULL AND ba_name <> ''", u.ID, *u.OutletID, from, to).Order("created_at desc").First(&mutation).Error != nil {
		return ""
	}
	return mutation.BA()
}

// GET /mutasi : halaman penuh.
func (h *MutationHandler) Index(c *gin.Context) {
	u := middleware.CurrentUser(c)
	counterHistory, ok := h.history(c, u, "", "", "counter_to_market")
	if !ok {
		return
	}
	marketHistory, ok := h.history(c, u, "", "", "market_to_counter")
	if !ok {
		return
	}
	direction := normalizeDirection(c.Query("direction"))
	productRequests := h.productRequestPage(c, u, direction, "/mutasi")
	h.r.HTML(c, http.StatusOK, "mutasi.html", gin.H{
		"Title":              "Input Mutasi",
		"Active":             "mutasi",
		"Form":               scanForm{Qty: 1, Direction: direction},
		"CounterHistory":     counterHistory,
		"MarketHistory":      marketHistory,
		"ProductRequests":    productRequests.Rows,
		"ProductRequestPage": productRequests.Page, "ProductRequestPages": productRequests.Pages,
		"ProductRequestPerPage": productRequests.PerPage, "ProductRequestTotal": productRequests.Total,
		"ProductRequestFrom": productRequests.From, "ProductRequestTo": productRequests.To,
		"ProductRequestPageItems": productRequests.PageItems, "ProductRequestPrevURL": productRequests.PrevURL,
		"ProductRequestNextURL": productRequests.NextURL, "ProductRequestFirstURL": productRequests.FirstURL,
		"ProductRequestLastURL": productRequests.LastURL,
		"ProductRequestDate":    productRequests.Date, "ProductRequestQuery": productRequests.Query,
		"WAURL": h.r.WhatsAppURL(fmt.Sprintf(
			"Halo Admin, saya %s (%s). Saya ingin menambahkan produk baru ke master data.",
			u.Name, outletName(u))),
	})
}

// GET /mutasi/form : form kosong (tombol Reset / Esc).
func (h *MutationHandler) Form(c *gin.Context) {
	u := middleware.CurrentUser(c)
	h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": scanForm{Qty: 0, BA: h.lastTodayBA(u), Direction: normalizeDirection(c.Query("direction"))}})
}

// GET /mutasi/input : halaman khusus untuk scan dan menyimpan mutasi.
func (h *MutationHandler) Input(c *gin.Context) {
	direction := normalizeDirection(c.Query("direction"))
	if direction == "" {
		c.Redirect(http.StatusFound, "/mutasi")
		return
	}
	u := middleware.CurrentUser(c)
	page, _ := strconv.Atoi(c.Query("page"))
	perPage, _ := strconv.Atoi(c.Query("per_page"))
	var hist historyView
	var ok bool
	if page > 1 || perPage > 0 {
		if page < 1 {
			page = 1
		}
		if perPage != 10 && perPage != 30 && perPage != 50 {
			perPage = 10
		}
		hist, ok = h.historyPage(c, u, strings.TrimSpace(c.Query("q")), strings.TrimSpace(c.Query("date")), direction, page, perPage)
	} else {
		hist, ok = h.history(c, u, "", "", direction)
	}
	if !ok {
		return
	}
	yesterday := clock.Now().AddDate(0, 0, -1).Format("2006-01-02")
	previous, ok := h.historyPage(c, u, "", yesterday, direction, 1, 10)
	if !ok {
		return
	}
	today, err := h.svc.ByDate(*u.OutletID, u.CategoryID, "", "")
	if err != nil {
		c.String(http.StatusInternalServerError, "Gagal memuat ringkasan input hari ini.")
		return
	}
	summary := inputSummary{Qty: today.TotalQty, Transactions: len(today.Rows)}
	// Pengajuan produk baru dihitung dari tabel product_requests sebagai
	// sumber status approval yang canonical. Ini tetap akurat meskipun data
	// mutation legacy belum memiliki status pending yang seragam.
	dayStart, dayEnd := clock.DayBounds(clock.Now())
	requestQuery := h.db.Model(&models.ProductRequest{}).
		Where("outlet_id = ? AND direction = ? AND status = ? AND requested_at >= ? AND requested_at < ?", *u.OutletID, direction, "pending", dayStart, dayEnd)
	if u.CategoryID != nil {
		requestQuery = requestQuery.Where("category_id = ?", *u.CategoryID)
	}
	var pendingNewProducts int64
	requestQuery.Count(&pendingNewProducts)
	summary.NewProducts = int(pendingNewProducts)
	productRequests := h.productRequestPage(c, u, direction, "/mutasi/input")
	successMessage := ""
	if c.Query("saved") == "1" {
		successMessage = strings.TrimSpace(c.Query("message"))
	}
	h.r.HTML(c, http.StatusOK, "mutasi.html", gin.H{
		"Title":              "Input Mutasi Barang",
		"Active":             "mutasi",
		"InputOnly":          true,
		"Form":               scanForm{Qty: 0, BA: h.lastTodayBA(u), Direction: direction, Success: successMessage},
		"History":            hist,
		"PreviousHistory":    previous,
		"InputSummary":       summary,
		"ProductRequests":    productRequests.Rows,
		"ProductRequestPage": productRequests.Page, "ProductRequestPages": productRequests.Pages,
		"ProductRequestPerPage": productRequests.PerPage, "ProductRequestTotal": productRequests.Total,
		"ProductRequestFrom": productRequests.From, "ProductRequestTo": productRequests.To,
		"ProductRequestPageItems": productRequests.PageItems, "ProductRequestPrevURL": productRequests.PrevURL,
		"ProductRequestNextURL": productRequests.NextURL, "ProductRequestFirstURL": productRequests.FirstURL,
		"ProductRequestLastURL": productRequests.LastURL,
		"ProductRequestDate":    productRequests.Date, "ProductRequestQuery": productRequests.Query,
		"WAURL": h.r.WhatsAppURL(fmt.Sprintf(
			"Halo Admin, saya %s (%s). Saya ingin menambahkan produk baru ke master data.",
			u.Name, outletName(u))),
	})
}

// GET /mutasi/history : riwayat mutasi PM berdasarkan bulan.
func (h *MutationHandler) HistoryPage(c *gin.Context) {
	u := middleware.CurrentUser(c)
	date := c.Query("date")
	now := clock.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, clock.WIB)
	if parsed, err := time.ParseInLocation("2006-01-02", date, clock.WIB); err == nil {
		start = parsed
	} else {
		date = start.Format("2006-01-02")
	}
	end := start.AddDate(0, 1, 0)
	direction := normalizeDirection(c.Query("direction"))
	q := strings.TrimSpace(c.Query("q"))
	rows, err := h.svc.Period(*u.OutletID, u.CategoryID, q, direction, start, end)
	if err != nil {
		c.String(http.StatusInternalServerError, "Gagal memuat riwayat.")
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(c.Query("per_page"))
	if perPage != 10 && perPage != 30 && perPage != 50 {
		perPage = 10
	}
	view := paginateHistory(rows, page, perPage)
	view.CurrentUserID = u.ID
	view.Query, view.Direction = q, direction
	view.Date = date
	if page > 1 {
		view.PrevURL = historyPageURL(date, direction, q, page-1, perPage)
	}
	if page < view.Pages {
		view.NextURL = historyPageURL(date, direction, q, page+1, perPage)
	}
	view.FirstURL = historyPageURL(date, direction, q, 1, perPage)
	view.LastURL = historyPageURL(date, direction, q, view.Pages, perPage)
	view.PageItems = buildProductPageItems(page, view.Pages, func(p int) string { return historyPageURL(date, direction, q, p, perPage) })
	if c.GetHeader("HX-Request") == "true" {
		h.r.Partial(c, http.StatusOK, "mutasi.html", "history_inner", gin.H{"History": view, "Target": "history-full", "Actions": u.Role == models.RolePM})
		return
	}
	h.r.HTML(c, http.StatusOK, "mutasi.html", gin.H{"Title": "Riwayat Mutasi", "Active": "mutasi", "HistoryPage": true, "History": view, "Date": date, "Direction": direction, "Query": q})
}

// GET /mutasi/lookup?barcode=... : isi otomatis kode & nama produk.
func (h *MutationHandler) Lookup(c *gin.Context) {
	u := middleware.CurrentUser(c)
	barcode := strings.TrimSpace(c.Query("barcode"))
	qty, _ := strconv.Atoi(strings.TrimSpace(c.Query("qty")))
	if qty < 0 {
		qty = 0
	}
	form := scanForm{Barcode: barcode, InputMode: normalizeInputMode(c.Query("input_mode")), ProductName: strings.TrimSpace(c.Query("product_name")), Qty: qty, BA: c.Query("ba_name"), Direction: normalizeDirection(c.Query("direction"))}
	if strings.TrimSpace(form.BA) == "" {
		form.BA = h.lastTodayBA(u)
	}

	p, err := h.svc.FindProductForUser(barcode, u)
	if err != nil {
		form.Error, form.WAURL = h.explain(u, barcode, err)
		h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
		return
	}
	form.Product = p
	if n, qty := h.svc.DuplicateTodayByDirection(*u.OutletID, barcode, form.Direction); n > 0 {
		form.Warning = fmt.Sprintf(
			"Produk ini sudah diinput %d kali hari ini di outlet ini (total %d pcs). Pastikan bukan input ganda dari shift lain.",
			n, qty)
	}
	h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
}

// GET /mutasi/riwayat?q=... : pencarian riwayat hari ini.
func (h *MutationHandler) History(c *gin.Context) {
	u := middleware.CurrentUser(c)
	perPage, _ := strconv.Atoi(c.Query("per_page"))
	if perPage != 10 && perPage != 30 && perPage != 50 {
		perPage = 10
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	hist, ok := h.historyPage(c, u, strings.TrimSpace(c.Query("q")), strings.TrimSpace(c.Query("date")), normalizeDirection(c.Query("direction")), page, perPage)
	if !ok {
		return
	}
	// The input page has its own panel id. Preserve it across pagination
	// requests so HTMX does not re-render the response with the wrong target.
	target := strings.TrimSpace(c.Query("target"))
	if target != "history-input" && target != "history-full" && target != "history-counter" && target != "history-market" {
		target = "history-counter"
		if hist.Direction == "market_to_counter" {
			target = "history-market"
		}
	}
	if c.GetHeader("HX-Request") != "true" {
		v := url.Values{"direction": []string{hist.Direction}, "page": []string{strconv.Itoa(hist.Page)}, "per_page": []string{strconv.Itoa(hist.PerPage)}}
		if hist.Query != "" {
			v.Set("q", hist.Query)
		}
		if hist.Date != "" {
			v.Set("date", hist.Date)
		}
		destination := "/mutasi"
		if target == "history-input" {
			destination = "/mutasi/input"
		}
		c.Redirect(http.StatusFound, destination+"?"+v.Encode())
		return
	}
	h.r.Partial(c, http.StatusOK, "mutasi.html", "history_inner", gin.H{"History": hist, "Target": target, "Actions": u.Role == models.RolePM})
}

// POST /mutasi : simpan. Hanya barcode, qty, dan ba_name yang dibaca dari form;
// outlet dari akun login, kode & nama produk dari master data.
func (h *MutationHandler) Create(c *gin.Context) {
	u := middleware.CurrentUser(c)
	barcode := strings.TrimSpace(c.PostForm("barcode"))
	inputMode := normalizeInputMode(c.PostForm("input_mode"))
	productName := strings.TrimSpace(c.PostForm("product_name"))
	direction := normalizeDirection(c.PostForm("direction"))
	qty, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("qty")))
	ba := c.PostForm("ba_name")
	product, lookupErr := h.svc.FindProductForUser(barcode, u)
	if qty == 0 {
		form := scanForm{Barcode: barcode, InputMode: inputMode, ProductName: productName, Qty: qty, BA: ba, Direction: direction, Error: "Jumlah mutasi tidak boleh 0."}
		if lookupErr == nil {
			form.Product = product
		}
		h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
		return
	}
	if errors.Is(lookupErr, service.ErrProductNotFound) && c.PostForm("request_new_product") != "1" {
		form := scanForm{Barcode: barcode, InputMode: inputMode, ProductName: productName, Qty: qty, BA: ba, Direction: direction, Error: service.ErrProductRequest.Error()}
		h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
		return
	}
	if errors.Is(lookupErr, service.ErrProductNotFound) && productName == "" {
		form := scanForm{Barcode: barcode, InputMode: inputMode, ProductName: productName, Qty: qty, BA: ba, Direction: direction, Error: "Nama produk wajib diisi sebelum mengajukan produk baru."}
		h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
		return
	}
	if errors.Is(lookupErr, service.ErrProductNotFound) {
		ba = strings.ToUpper(strings.TrimSpace(ba))
		req := &models.ProductRequest{Barcode: barcode, ProductName: productName, Qty: qty, Direction: direction, OutletID: *u.OutletID, UserID: u.ID, CategoryID: u.CategoryID, Status: "pending", RequestedAt: clock.Now()}
		if ba != "" {
			req.BAName = &ba
		}
		if qty < 1 || qty > service.MaxQty {
			form := scanForm{Barcode: barcode, InputMode: inputMode, ProductName: productName, Qty: qty, BA: ba, Direction: direction, Error: service.ErrQtyInvalid.Error()}
			h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
			return
		}
		err := h.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(req).Error; err != nil {
				return err
			}
			mutation := &models.Mutation{Barcode: barcode, ProductName: productName, Direction: direction, Status: "pending", Qty: qty, BAName: req.BAName, OutletID: req.OutletID, UserID: req.UserID, CreatedAt: req.RequestedAt}
			if err := tx.Create(mutation).Error; err != nil {
				return err
			}
			return tx.Model(req).Update("mutation_id", mutation.ID).Error
		})
		if err != nil {
			form := scanForm{Barcode: barcode, InputMode: inputMode, ProductName: productName, Qty: qty, BA: ba, Direction: direction, Error: "Pengajuan produk gagal disimpan."}
			h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
			return
		}
		h.db.Create(&models.AuditLog{UserID: &u.ID, OutletID: u.OutletID, Action: "product_request_create", Detail: fmt.Sprintf("Produk: %s | Barcode: %s | Outlet: %s | Pengaju: %s | Jumlah: %d pcs | Arah: %s", req.ProductName, req.Barcode, outletName(u), u.Name, req.Qty, req.Direction), CreatedAt: clock.Now()})
		message := fmt.Sprintf("Pengajuan produk berhasil dikirim: %d pcs. Menunggu Super Admin melengkapi data.", qty)
		redirectURL := "/mutasi/input?direction=" + url.QueryEscape(direction) + "&saved=1&message=" + url.QueryEscape(message)
		if c.GetHeader("HX-Request") == "true" {
			c.Header("HX-Redirect", redirectURL)
			c.Status(http.StatusNoContent)
		} else {
			c.Redirect(http.StatusSeeOther, redirectURL)
		}
		return
	}

	m, err := h.svc.Add(u, barcode, productName, direction, qty, ba)
	if err != nil {
		form := scanForm{Barcode: barcode, InputMode: inputMode, Qty: qty, BA: ba, Direction: direction}
		if form.Qty < 1 {
			form.Qty = 1
		}
		form.Error, form.WAURL = h.explain(u, barcode, err)
		if p, e := h.svc.FindProductForUser(barcode, u); e == nil {
			form.Product = p
		}
		form.ProductName = productName
		h.r.Partial(c, http.StatusOK, "mutasi.html", "scan_form", gin.H{"Form": form})
		return
	}
	direction = m.Direction

	message := fmt.Sprintf("Tersimpan: %d pcs %s", m.Qty, m.ProductName)
	if m.Status == "pending" {
		message = fmt.Sprintf("Pengajuan produk berhasil dikirim: %d pcs. Menunggu Admin melengkapi data produk.", m.Qty)
	}
	redirectURL := "/mutasi/input?direction=" + url.QueryEscape(direction) + "&saved=1&message=" + url.QueryEscape(message)
	if c.GetHeader("HX-Request") == "true" {
		c.Header("HX-Redirect", redirectURL)
		c.Status(http.StatusNoContent)
	} else {
		c.Redirect(http.StatusSeeOther, redirectURL)
	}
}

func (h *MutationHandler) UpdateQty(c *gin.Context) {
	u := middleware.CurrentUser(c)
	id, _ := strconv.ParseUint(c.PostForm("mutation_id"), 10, 64)
	qty, _ := strconv.ParseUint(c.PostForm("qty"), 10, 64)
	var before models.Mutation
	oldQty := -1
	if u != nil && u.OutletID != nil && h.db.Preload("Outlet").Where("id = ? AND outlet_id = ?", uint(id), *u.OutletID).First(&before).Error == nil {
		oldQty = before.Qty
	}
	if err := h.svc.UpdateQtyForPM(u, uint(id), uint(qty)); err != nil {
		c.String(http.StatusBadRequest, "Gagal menyimpan perubahan qty.")
		return
	}
	if oldQty >= 0 && oldQty != int(qty) {
		h.db.Create(&models.AuditLog{
			UserID: &u.ID, OutletID: u.OutletID, Action: "mutation_qty_update",
			Detail: fmt.Sprintf("Produk: %s | Barcode: %s | Outlet: %s | Dari %d pcs menjadi %d pcs | Arah: %s", before.ProductName, before.Barcode, before.Outlet.Name, oldQty, qty, before.Direction), CreatedAt: clock.Now(),
		})
	}
	hist, ok := h.history(c, u, "", "", normalizeDirection(c.PostForm("direction")))
	if !ok {
		return
	}
	c.Header("HX-Trigger", "mutation-edit-saved")
	h.r.Partial(c, http.StatusOK, "mutasi.html", "history_inner", gin.H{"History": hist, "Target": "history-input", "Actions": true})
}

func (h *MutationHandler) EditHistory(c *gin.Context) {
	u := middleware.CurrentUser(c)
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	rows, err := h.svc.EditHistory(u, uint(id))
	if err != nil {
		c.String(http.StatusNotFound, "Riwayat edit tidak ditemukan.")
		return
	}
	h.r.Partial(c, http.StatusOK, "mutasi.html", "mutation_edit_history", gin.H{"Rows": rows})
}

// history memuat riwayat hari ini. c boleh nil (tidak menulis respons error).
func (h *MutationHandler) history(c *gin.Context, u *models.User, q, date, direction string) (historyView, bool) {
	return h.historyPage(c, u, q, date, direction, 1, 10)
}

func (h *MutationHandler) historyPage(c *gin.Context, u *models.User, q, date, direction string, page, perPage int) (historyView, bool) {
	res, err := h.svc.ByDate(*u.OutletID, u.CategoryID, q, date)
	if err != nil {
		log.Printf("riwayat mutasi gagal: %v", err)
		if c != nil {
			c.String(http.StatusInternalServerError, "Gagal memuat riwayat.")
		}
		return historyView{}, false
	}
	rows := make([]models.Mutation, 0, len(res.Rows))
	for _, row := range res.Rows {
		if row.Direction == direction {
			rows = append(rows, row)
		}
	}
	// Pengajuan produk baru dicatat atas nama PM, lalu kategorinya dapat
	// dilengkapi admin saat approval. Jika kategori approval berbeda dari
	// kategori akun PM, tetap tampilkan mutasi milik PM tersebut berdasarkan
	// outlet, arah, dan tanggal pengajuan.
	hasOwnMutation := false
	for _, row := range rows {
		if row.UserID == u.ID {
			hasOwnMutation = true
			break
		}
	}
	if !hasOwnMutation && u.Role == models.RolePM && u.CategoryID != nil {
		all, fallbackErr := h.svc.ByDate(*u.OutletID, nil, q, date)
		if fallbackErr == nil {
			for _, row := range all.Rows {
				if row.Direction == direction && row.UserID == u.ID {
					rows = append(rows, row)
				}
			}
		}
	}
	totalQty := 0
	for _, row := range rows {
		totalQty += row.Qty
	}
	if perPage < 1 {
		perPage = 10
	}
	pages := (len(rows) + perPage - 1) / perPage
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * perPage
	end := start + perPage
	if start > len(rows) {
		start = len(rows)
	}
	if end > len(rows) {
		end = len(rows)
	}
	target := strings.TrimSpace(c.Query("target"))
	if target != "history-input" && target != "history-full" && target != "history-counter" && target != "history-market" {
		if c.Request != nil && c.Request.URL.Path == "/mutasi/input" {
			target = "history-input"
		} else if direction == "market_to_counter" {
			target = "history-market"
		} else {
			target = "history-counter"
		}
	}
	view := historyView{Rows: rows[start:end], TotalQty: totalQty, Total: len(rows), Page: page, Pages: pages, PerPage: perPage, Query: q, Date: res.Date, Direction: direction, CurrentUserID: u.ID}
	if page > 1 {
		view.PrevURL = historyURL(target, direction, q, date, page-1, perPage)
	}
	if page < pages {
		view.NextURL = historyURL(target, direction, q, date, page+1, perPage)
	}
	view.FirstURL = historyURL(target, direction, q, date, 1, perPage)
	view.LastURL = historyURL(target, direction, q, date, pages, perPage)
	view.PageItems = buildProductPageItems(page, pages, func(p int) string { return historyURL(target, direction, q, date, p, perPage) })
	return view, true
}

func historyURL(target, direction, q, date string, page, perPage int) string {
	v := url.Values{}
	v.Set("direction", direction)
	v.Set("q", q)
	if date != "" {
		v.Set("date", date)
	}
	v.Set("page", strconv.Itoa(page))
	v.Set("per_page", strconv.Itoa(perPage))
	v.Set("target", target)
	return "/mutasi/riwayat?" + v.Encode()
}

func historyPageURL(date, direction, q string, page, perPage int) string {
	v := url.Values{"date": []string{date}, "direction": []string{direction}, "q": []string{q}, "page": []string{strconv.Itoa(page)}, "per_page": []string{strconv.Itoa(perPage)}}
	return "/mutasi/history?" + v.Encode()
}

func paginateHistory(rows []models.Mutation, page, perPage int) historyView {
	if perPage < 1 {
		perPage = 10
	}
	pages := (len(rows) + perPage - 1) / perPage
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * perPage
	if start > len(rows) {
		start = len(rows)
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	totalQty := 0
	for _, row := range rows {
		totalQty += row.Qty
	}
	return historyView{Rows: rows[start:end], Total: len(rows), TotalQty: totalQty, Page: page, Pages: pages, PerPage: perPage}
}

func normalizeDirection(direction string) string {
	switch direction {
	case "market_to_counter", "counter_to_market":
		return direction
	}
	return ""
}

// explain mengubah error service menjadi pesan untuk PM (+ link WA bila produk belum terdaftar).
func (h *MutationHandler) explain(u *models.User, barcode string, err error) (msg, waURL string) {
	switch {
	case errors.Is(err, service.ErrProductNotFound):
		msg = fmt.Sprintf("Barkode %s belum terdaftar di master data.", barcode)
		waURL = h.r.WhatsAppURL(fmt.Sprintf(
			"Halo Admin, saya %s (%s). Mohon tambahkan produk baru ke master data.\nBarkode: %s",
			u.Name, outletName(u), barcode))
	case errors.Is(err, service.ErrBarcodeEmpty),
		errors.Is(err, service.ErrQtyInvalid),
		errors.Is(err, service.ErrBATooLong),
		errors.Is(err, service.ErrNoOutlet),
		errors.Is(err, service.ErrProductRequest):
		msg = err.Error()
	case strings.Contains(err.Error(), "Nama produk wajib"):
		msg = err.Error()
	default:
		log.Printf("mutasi gagal: %v", err)
		msg = "Terjadi kesalahan saat menyimpan. Coba lagi."
	}
	return msg, waURL
}

func outletName(u *models.User) string {
	if u.Outlet != nil {
		return u.Outlet.Name
	}
	return ""
}
