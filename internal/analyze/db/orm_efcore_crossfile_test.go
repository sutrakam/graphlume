package db

import "testing"

// declares it; a receiver not named like a context is not read.
func TestORMEFCoreDbSetOfAnotherFile(t *testing.T) {
	src := `using Microsoft.EntityFrameworkCore;

public class QueryHandler
{
    public async Task Handle(Command message)
    {
        var article = await context.Articles.FirstOrDefaultAsync(x => x.Slug == message.Slug);
        await context.ArticleFavorites.AddAsync(favorite);
        var rows = await db.Todos.Where(t => t.Id == id)
            .ExecuteDeleteAsync();
        order.Items.Where(i => i.Open).ToList();
    }
}
`
	checkSummary(t, "src/Features/Favorites/Add.cs", src, []string{
		"7 efcore.FirstOrDefaultAsync READ @entity:?efcore:articles certain",
		"8 efcore.AddAsync WRITE @entity:?efcore:articlefavorites certain",
		"9 efcore.ExecuteDeleteAsync WRITE @entity:?efcore:todos certain",
	})
}
