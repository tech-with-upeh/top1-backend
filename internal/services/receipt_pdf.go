package services

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"top1/internal/models"
)

// buildWalletReceiptPDF renders a compact single-page PDF with Helvetica text.
// It intentionally uses only ASCII-safe strings so it needs no external font or
// PDF dependency.
func buildWalletReceiptPDF(receipt *models.WalletReceipt) ([]byte, error) {
	if receipt == nil {
		return nil, fmt.Errorf("receipt is nil")
	}
	userName := strings.TrimSpace(receipt.User.FirstName + " " + receipt.User.LastName)
	if userName == "" {
		userName = receipt.User.ID.String()
	}
	lines := []string{
		"Top1 Wallet Receipt",
		"",
		"Receipt number: " + receipt.ReceiptNumber,
		"Issued: " + receipt.IssuedAt.UTC().Format(time.RFC3339),
		"User: " + userName,
	}
	if receipt.User.Email != "" {
		lines = append(lines, "Email: "+receipt.User.Email)
	}
	lines = append(lines,
		"Transaction ID: "+receipt.TransactionID.String(),
		"Description: "+receipt.Description,
		"Amount: "+receipt.AmountDisplay,
		"Direction: "+receipt.Direction,
		"Wallet bucket: "+receipt.WalletBucket,
		"Status: "+receipt.Status,
		"Type: "+receipt.Type,
	)
	if receipt.PaymentMethod != "" {
		lines = append(lines, "Payment method: "+receipt.PaymentMethod)
	}
	if receipt.Provider != "" {
		lines = append(lines, "Provider: "+receipt.Provider)
	}
	if receipt.ProviderTransactionID != "" {
		lines = append(lines, "Provider transaction ID: "+receipt.ProviderTransactionID)
	}
	if receipt.ProviderReference != "" {
		lines = append(lines, "Provider reference: "+receipt.ProviderReference)
	}
	if receipt.TxRef != "" {
		lines = append(lines, "Tx ref: "+receipt.TxRef)
	}
	lines = append(lines, "Created: "+receipt.CreatedAt.UTC().Format(time.RFC3339))
	if receipt.SettledAt != nil {
		lines = append(lines, "Settled: "+receipt.SettledAt.UTC().Format(time.RFC3339))
	}

	var content strings.Builder
	content.WriteString("BT\n")
	content.WriteString("/F1 12 Tf\n")
	content.WriteString("50 760 Td\n")
	content.WriteString("20 TL\n")
	for index, line := range lines {
		escaped := pdfASCII(line)
		if index == 0 {
			content.WriteString("(" + escaped + ") Tj\n")
			content.WriteString("T*\n")
			content.WriteString("(------------------------------------------------------------) Tj\n")
			content.WriteString("T*\n")
			continue
		}
		content.WriteString("(" + escaped + ") Tj\n")
		content.WriteString("T*\n")
	}
	content.WriteString("ET\n")

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content.String()), content.String()),
	}

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = pdf.Len()
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xrefOffset := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n", len(objects)+1)
	pdf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return pdf.Bytes(), nil
}

func pdfASCII(text string) string {
	var builder strings.Builder
	for _, r := range text {
		switch {
		case r == '(':
			builder.WriteString("\\(")
		case r == ')':
			builder.WriteString("\\)")
		case r == '\\':
			builder.WriteString("\\\\")
		case r >= 32 && r <= 126:
			builder.WriteRune(r)
		case r == '\n' || r == '\r' || r == '\t':
			builder.WriteByte(' ')
		default:
			builder.WriteByte('?')
		}
	}
	return builder.String()
}
