package history

const MicrosoftWarning = "[minor] Fixed incorrect URI for xmlns:MicrosoftPhoto"

func IFDWarning(output, stage string, retry bool) bool {
	const pointer = "IFD0 pointer references previous IFD0 directory"
	if retry {
		return output == "Warning: "+pointer+" - "+stage+"\n"
	}
	return output == "Warning: "+MicrosoftWarning+" - "+stage+"\nError: [minor] "+pointer+" - "+stage+"\n"
}
