class ArticlesController < ApplicationController
  def show
    @article = Article.find_by_slug!(params[:slug])
  end

  def recent
    @articles = Article.published.order(:created_at)
  end

  def authors
    @users = LegacyUser.where(active: true)
  end

  def destroy
    @article = Article.find_by_slug!(params[:slug])
    @article.destroy
  end

  def comment
    @comment = @article.comments.new(body: params[:body])
    @comment.save
  end

  def not_models
    File.exists?("articles")
    Widget.find(1)
    note = "Article.where is how articles are read"
  end
end
