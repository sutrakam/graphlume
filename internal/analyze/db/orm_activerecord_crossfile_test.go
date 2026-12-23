package db

import "testing"

// A Rails controller's query on a model constant is staged by the class's
// name, a dynamic finder included, and binds only to a model declared under
// app/models; a file outside app/ and lib/ is not read.
func TestORMActiveRecordConstantOfAnotherFile(t *testing.T) {
	src := `class ArticlesController < ApplicationController
  def show
    @article = Article.find_by_slug!(params[:slug])
  end

  def create
    Article.create(article_params)
    Rails.logger.info("x")
  end
end
`
	checkSummary(t, "app/controllers/articles_controller.rb", src, []string{
		"3 activerecord.find_by_slug READ @entity:?:article certain",
		"7 activerecord.create WRITE @entity:?:article certain",
	})
	checkSummary(t, "script/seed.rb", src, nil)
}
