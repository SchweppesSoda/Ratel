package maintenance

// CheckWorkBuddyClosed uses the same process and runtime registry census for
// diagnostic cleanup and offline session transactions.
func CheckWorkBuddyClosed(root string) error {
	return workBuddyClosed(root)
}
