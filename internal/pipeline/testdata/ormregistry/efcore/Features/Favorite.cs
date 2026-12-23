using System.Linq;

namespace App.Features
{
    public class FavoriteHandler
    {
        private readonly AppContext _context;

        public FavoriteHandler(AppContext context)
        {
            _context = context;
        }

        public object Find(string slug)
        {
            return _context
                .Articles
                .Where(a => a.Slug == slug)
                .FirstOrDefault();
        }

        public void Add(Tag tag)
        {
            _context.Tags.Add(tag);
        }

        public int Count(Basket basket)
        {
            return basket.Articles.Count();
        }
    }
}
