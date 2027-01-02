package teams

import "strings"

// docType names a file's type as Slack's server would, by its extension: what its card
// reads under the name.
func docType(ext string) string {
	switch ext = strings.ToLower(ext); ext {
	case "doc", "docx", "docm":
		return say("Word Document", "Documento do Word")
	case "dot", "dotx":
		return say("Word Template", "Modelo do Word")
	case "xls", "xlsx", "xlsm", "xlsb":
		return say("Excel Spreadsheet", "Planilha do Excel")
	case "ppt", "pptx", "pptm", "pps", "ppsx":
		return say("PowerPoint Presentation", "Apresentação do PowerPoint")
	case "one", "onetoc2":
		return say("OneNote Notebook", "Bloco do OneNote")
	case "vsd", "vsdx":
		return say("Visio Drawing", "Desenho do Visio")
	case "msg", "eml":
		return say("Email", "E-mail")
	case "txt", "log":
		return say("Plain Text", "Texto simples")
	case "jpg", "jpeg":
		return "JPEG"
	case "zip":
		return "Zip"
	case "md":
		return "Markdown"
	}
	return strings.ToUpper(ext)
}
