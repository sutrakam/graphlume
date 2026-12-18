Rails.application.routes.draw do
  concern :commentable do
    resources :comments, only: [:index, :create]
  end

  scope :api, defaults: { format: :json } do
    devise_for :users, controllers: { sessions: :sessions }, skip: [:registrations],
                       path_names: { sign_in: :login }

    resource :user, only: [:show, :update]

    resources :profiles, param: :username, only: [:show] do
      resource :follow, only: [:create, :destroy]
    end

    resources :articles, param: :slug, except: [:edit, :new] do
      resource :favorite, only: %i[create destroy]
      get :feed, on: :collection
      member do
        post 'publish'
      end
      concerns :commentable
    end

    resources :tags,
              only: [:index]

    resources :drafts, only: ALLOWED
  end

  namespace :admin do
    root to: 'dashboard#index'
    resources :reports, only: :index
    namespace :v2, path: 'next', module: 'second' do
      get 'stats', to: 'stats#show'
    end
  end

  scope module: 'legacy', path: 'old' do
    get 'items/:id', to: 'items#show'
    match 'search', to: 'items#search', via: [:get, :post]
  end

  scope ':locale' do
    controller :pages do
      get 'about'
      get 'terms', action: :legal
    end
  end

  resources :posts, shallow: true, only: [:index] do
    resources :notes, only: [:index, :show]
  end

  get('/ping' => 'health#ping')
  get 'docs', to: redirect('/documentation')
  get 'photos/recent'
  mount Sidekiq::Web => '/sidekiq'
  root 'home#index'
end
